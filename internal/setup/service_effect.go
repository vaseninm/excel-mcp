package setup

import (
	"net"
	"reflect"
	"strconv"
	"strings"
	"time"
)

type ServiceAction string

const (
	ServiceDirectory ServiceAction = "prepare-directory"
	ServiceFile      ServiceAction = "publish-plist"
	ServiceStart     ServiceAction = "bootstrap"
	ServiceStop      ServiceAction = "bootout"
)

// Directory proof has no file digest: shared directory contents are not owned
// by this installation and must never be deleted/restored by reconciliation.
type DirectoryProof struct {
	Exists         bool   `json:"exists"`
	Identity       string `json:"identity"`
	Mode           uint32 `json:"mode"`
	Group          uint32 `json:"group"`
	MetadataSHA256 string `json:"metadata_sha256"`
}

func (proof DirectoryProof) valid() bool {
	if !proof.Exists {
		return proof == (DirectoryProof{})
	}
	return safeLabel(proof.Identity) && proof.Mode <= 0o777 && proof.Mode&0o022 == 0 && proof.Mode&0o500 == 0o500 && digest(proof.MetadataSHA256)
}

type ServiceProof struct {
	File    FileProof          `json:"file"`
	Service ServiceObservation `json:"service"`
}

// This is evidence, not a start/stop command. A committed bootstrap additionally
// requires an authenticated TLS identity check against the effect's bound
// installation/generation/origin and this same PID, by the trusted adapter.
type ServiceEffect struct {
	ID              string                `json:"id"`
	Generation      uint64                `json:"generation"`
	RuntimeSHA256   string                `json:"runtime_sha256"`
	Origin          string                `json:"origin"`
	Agent           LaunchAgent           `json:"agent"`
	Action          ServiceAction         `json:"action"`
	Repair          *ResourceRepairSource `json:"repair_source,omitempty"`
	BeforeDirectory *DirectoryProof       `json:"before_directory,omitempty"`
	AfterDirectory  *DirectoryProof       `json:"after_directory,omitempty"`
	BeforeFile      *FileProof            `json:"before_file,omitempty"`
	Prepared        *ClientPreparedFile   `json:"prepared,omitempty"`
	AfterFile       *FileProof            `json:"after_file,omitempty"`
	BeforeService   *ServiceObservation   `json:"before_service,omitempty"`
	AfterService    *ServiceProof         `json:"after_service,omitempty"`
	Phase           EffectPhase           `json:"phase"`
	CreatedAt       time.Time             `json:"created_at"`
	UpdatedAt       time.Time             `json:"updated_at"`
}

func (effect ServiceEffect) validFile(proof FileProof) bool {
	plist, err := LaunchAgentPlist(effect.Agent)
	return err == nil && proof.Exists && proof.validate(true) == nil && proof.Mode == 0o600 && proof.SHA256 == contentDigest(plist)
}

func (effect ServiceEffect) Validate() error {
	if !effectIdentity(effect.ID) || effect.Generation == 0 || !digest(effect.RuntimeSHA256) || !effect.Agent.valid() || !validServiceOrigin(effect.Origin) ||
		!timestamp(effect.CreatedAt) || !timestamp(effect.UpdatedAt) || effect.UpdatedAt.Before(effect.CreatedAt) {
		return ErrInvalidModel
	}
	if effect.Repair != nil && (effect.Action != ServiceFile || !effect.Repair.valid(ResourceService, "", effect.Agent.Path, effect.Generation) ||
		effect.Repair.Before.Runtime.InstallationID != effect.Agent.InstallationID || effect.Repair.Before.Installation.RuntimeSHA256 != effect.RuntimeSHA256 ||
		effect.Repair.Before.Runtime.Origin != effect.Origin) {
		return ErrInvalidModel
	}
	after := false
	switch effect.Action {
	case ServiceDirectory:
		if effect.BeforeDirectory == nil || *effect.BeforeDirectory != (DirectoryProof{}) || effect.BeforeFile != nil || effect.Prepared != nil ||
			effect.AfterFile != nil || effect.BeforeService != nil || effect.AfterService != nil {
			return ErrInvalidModel
		}
		if effect.AfterDirectory != nil {
			if !effect.AfterDirectory.valid() || !effect.AfterDirectory.Exists || effect.AfterDirectory.Mode != 0o700 {
				return ErrInvalidModel
			}
			after = true
		}
	case ServiceFile:
		if effect.BeforeFile == nil || *effect.BeforeFile != (FileProof{}) || effect.BeforeDirectory != nil || effect.AfterDirectory != nil || effect.BeforeService != nil || effect.AfterService != nil {
			return ErrInvalidModel
		}
		if effect.Prepared != nil && (effect.Prepared.Validate() != nil || !effect.validFile(effect.Prepared.Proof)) {
			return ErrInvalidModel
		}
		if effect.AfterFile != nil {
			if effect.Prepared == nil || !effect.validFile(*effect.AfterFile) || *effect.AfterFile != effect.Prepared.Proof {
				return ErrInvalidModel
			}
			after = true
		}
	case ServiceStart, ServiceStop:
		if effect.BeforeDirectory != nil || effect.AfterDirectory != nil || effect.Prepared != nil || effect.AfterFile != nil ||
			effect.BeforeFile == nil || !effect.validFile(*effect.BeforeFile) || effect.BeforeService == nil || !effect.BeforeService.valid() {
			return ErrInvalidModel
		}
		if effect.Action == ServiceStart && *effect.BeforeService != (ServiceObservation{}) ||
			effect.Action == ServiceStop && (!effect.BeforeService.Loaded || effect.BeforeService.ProcessID == 0) {
			return ErrInvalidModel
		}
		if effect.AfterService != nil {
			proof := *effect.AfterService
			if proof.File != *effect.BeforeFile || !proof.Service.valid() ||
				effect.Action == ServiceStart && (!proof.Service.Loaded || proof.Service.ProcessID == 0) ||
				effect.Action == ServiceStop && proof.Service != (ServiceObservation{}) {
				return ErrInvalidModel
			}
			after = true
		}
	default:
		return ErrInvalidModel
	}
	switch effect.Phase {
	case EffectCommitted:
		if !after {
			return ErrInvalidModel
		}
	case EffectIntent, EffectUnknown, EffectNotApplied:
		if after {
			return ErrInvalidModel
		}
	case EffectConflict: // Preserve old verified receipt, even if current state differs.
	default:
		return ErrInvalidModel
	}
	return nil
}

func validServiceOrigin(origin string) bool {
	endpoint := strings.TrimPrefix(origin, "https://")
	host, text, err := net.SplitHostPort(endpoint)
	port, portErr := strconv.Atoi(text)
	return err == nil && portErr == nil && host == "127.0.0.1" && port >= 1024 && port <= 65535 && strconv.Itoa(port) == text && origin == "https://"+endpoint
}

func validServiceAdvance(old, current ServiceEffect) bool {
	if old.Validate() != nil || current.Validate() != nil || current.UpdatedAt.Before(old.UpdatedAt) || old.Phase == EffectNotApplied {
		return false
	}
	a, b := old, current
	a.Phase, b.Phase = "", ""
	a.UpdatedAt, b.UpdatedAt = old.CreatedAt, old.CreatedAt
	a.Prepared, b.Prepared, a.AfterFile, b.AfterFile, a.AfterService, b.AfterService, a.AfterDirectory, b.AfterDirectory = nil, nil, nil, nil, nil, nil, nil, nil
	if !reflect.DeepEqual(a, b) || (old.Phase != EffectIntent && current.Phase == EffectIntent) {
		return false
	}
	if !reflect.DeepEqual(old.Prepared, current.Prepared) && (old.Prepared != nil || old.Phase != EffectIntent || current.Phase != EffectIntent) {
		return false
	}
	// Preparing and committing are separate durable boundaries.
	if old.Prepared == nil && current.Prepared != nil && (current.AfterFile != nil || current.AfterDirectory != nil || current.AfterService != nil) {
		return false
	}
	if (old.AfterFile != nil && !reflect.DeepEqual(old.AfterFile, current.AfterFile)) ||
		(old.AfterDirectory != nil && !reflect.DeepEqual(old.AfterDirectory, current.AfterDirectory)) ||
		(old.AfterService != nil && !reflect.DeepEqual(old.AfterService, current.AfterService)) {
		return false
	}
	if old.hasReceipt() && current.Phase != EffectCommitted && current.Phase != EffectConflict {
		return false
	}
	if !old.hasReceipt() && current.hasReceipt() && current.Phase != EffectCommitted {
		return false
	}
	return true
}

func (effect ServiceEffect) hasReceipt() bool {
	return effect.AfterFile != nil || effect.AfterDirectory != nil || effect.AfterService != nil
}

func pendingService(effect ServiceEffect) bool {
	return effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict
}
