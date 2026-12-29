package setup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func testServiceEffect(action ServiceAction) ServiceEffect {
	runtime := testRuntime()
	agent, _ := ManagedLaunchAgent(runtime, testPlatform())
	raw, _ := json.Marshal(runtime)
	effect := ServiceEffect{ID: "effect-v1." + strings.Repeat("e", 32), Generation: 1, RuntimeSHA256: contentDigest(raw), Origin: runtime.Origin, Agent: agent,
		Action: action, Phase: EffectIntent, CreatedAt: testNow(), UpdatedAt: testNow()}
	switch action {
	case ServiceDirectory:
		effect.BeforeDirectory = &DirectoryProof{}
	case ServiceFile:
		effect.BeforeFile = &FileProof{}
	case ServiceStart, ServiceStop:
		plist, _ := LaunchAgentPlist(agent)
		effect.BeforeFile = &FileProof{Exists: true, Identity: "dev:owned-plist", SHA256: contentDigest(plist), Mode: 0o600, Group: 20, MetadataSHA256: contentDigest(nil)}
		effect.BeforeService = &ServiceObservation{}
		if action == ServiceStop {
			effect.BeforeService = &ServiceObservation{Loaded: true, ProcessID: 77}
		}
	}
	return effect
}

func serviceTestJournal(effect ServiceEffect) FileEffectJournal {
	return FileEffectJournal{Version: ModelVersion, InstallationID: effect.Agent.InstallationID, Generation: effect.Generation, Sequence: 1,
		UpdatedAt: effect.UpdatedAt, Effects: []FileEffect{}, Services: []ServiceEffect{effect}}
}

func TestServiceEffectTypedProofsStrictCodecAndNoNativeAuthority(t *testing.T) {
	for _, action := range []ServiceAction{ServiceDirectory, ServiceFile, ServiceStart, ServiceStop} {
		effect := testServiceEffect(action)
		journal := serviceTestJournal(effect)
		raw, err := json.Marshal(journal)
		if err != nil || journal.Validate() != nil {
			t.Fatal(action, err)
		}
		if _, err := ReadFileEffectJournal(bytes.NewReader(raw)); err != nil {
			t.Fatal(action, err)
		}
		for _, mutation := range []func(*ServiceEffect){
			func(e *ServiceEffect) { e.Action = "kill" },
			func(e *ServiceEffect) { e.Phase = EffectCommitted },
			func(e *ServiceEffect) { e.Origin = "https://localhost:3000" },
			func(e *ServiceEffect) { e.Agent.Domain = "system" },
			func(e *ServiceEffect) { e.BeforeFile = nil; e.BeforeDirectory = nil; e.BeforeService = nil },
			func(e *ServiceEffect) { e.Generation = 0 },
			func(e *ServiceEffect) { e.RuntimeSHA256 = "owner-secret" },
			func(e *ServiceEffect) { e.UpdatedAt = e.CreatedAt.Add(-time.Second) },
		} {
			bad := effect
			mutation(&bad)
			if bad.Validate() == nil {
				t.Fatal("invalid typed effect accepted", action)
			}
		}
		for _, bad := range [][]byte{
			bytes.Replace(raw, []byte(`"action":`), []byte(`"Action":`), 1),
			bytes.Replace(raw, []byte(`"action":`), []byte(`"action":"bootstrap","action":`), 1),
			bytes.Replace(raw, []byte(`"agent":{`), []byte(`"agent":{"argv":"DO-NOT-ECHO",`), 1),
			append(raw, []byte(` {}`)...),
			append(raw, 0xff),
		} {
			if _, err := ReadFileEffectJournal(bytes.NewReader(bad)); err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("unsafe codec", err)
			}
		}
	}
	start := testServiceEffect(ServiceStart)
	loaded := ServiceObservation{Loaded: true, ProcessID: 77}
	start.BeforeService = &loaded
	if start.Validate() == nil {
		t.Fatal("unverified loaded job made writable start intent")
	}
	start = testServiceEffect(ServiceStart)
	proof := ServiceProof{File: *start.BeforeFile, Service: ServiceObservation{Loaded: true, ProcessID: 77}}
	start.AfterService, start.Phase = &proof, EffectCommitted
	if start.Validate() != nil {
		t.Fatal("valid observation rejected")
	}
	proof.Service.ProcessID = 0
	if start.Validate() == nil {
		t.Fatal("plist/loaded flag inferred running service")
	}
}

func TestServiceJournalRetainsHistoryAndSingleNativeCheckpoint(t *testing.T) {
	effect := testServiceEffect(ServiceFile)
	before := serviceTestJournal(effect)
	plist, _ := LaunchAgentPlist(effect.Agent)
	proof := FileProof{Exists: true, Identity: "dev:prepared", SHA256: contentDigest(plist), Mode: 0o600, Group: 20, MetadataSHA256: contentDigest(nil)}
	prepared := ClientPreparedFile{Name: ".excel-mcp-client-" + strings.Repeat("b", 32), Proof: proof}
	next := before
	next.Services = append([]ServiceEffect(nil), before.Services...)
	next.Sequence++
	next.UpdatedAt = testNow().Add(time.Second)
	next.Services[0].Prepared = &prepared
	next.Services[0].UpdatedAt = next.UpdatedAt
	if !validJournalAdvance(before, next) {
		t.Fatal("prepared checkpoint rejected")
	}
	combined := next
	combined.Services = append([]ServiceEffect(nil), next.Services...)
	combined.Services[0].AfterFile, combined.Services[0].Phase = &proof, EffectCommitted
	if validJournalAdvance(before, combined) {
		t.Fatal("prepared + commit skipped durable boundary")
	}
	committed := combined
	committed.Sequence++
	committed.UpdatedAt = committed.UpdatedAt.Add(time.Second)
	committed.Services[0].UpdatedAt = committed.UpdatedAt
	if !validJournalAdvance(next, committed) {
		t.Fatal("commit rejected")
	}
	for _, mutate := range []func(*ServiceEffect){
		func(e *ServiceEffect) { e.Prepared = nil },
		func(e *ServiceEffect) {
			p := *e.Prepared
			p.Name = ".excel-mcp-client-" + strings.Repeat("c", 32)
			e.Prepared = &p
		},
		func(e *ServiceEffect) { e.AfterFile = nil },
		func(e *ServiceEffect) { e.Phase = EffectIntent },
		func(e *ServiceEffect) { e.Origin = "https://127.0.0.1:3001" },
		func(e *ServiceEffect) { p := *e.AfterFile; p.Identity = "dev:substituted"; e.AfterFile = &p },
	} {
		bad := committed
		bad.Services = append([]ServiceEffect(nil), committed.Services...)
		bad.Sequence++
		mutate(&bad.Services[0])
		if validJournalAdvance(committed, bad) {
			t.Fatal("receipt or intent overwritten")
		}
	}
	for _, phase := range []EffectPhase{EffectIntent, EffectUnknown, EffectConflict} {
		journal := serviceTestJournal(testServiceEffect(ServiceDirectory))
		journal.Services[0].Phase = phase
		later := testServiceEffect(ServiceFile)
		later.ID = "effect-v1." + strings.Repeat("f", 32)
		journal.Services = append(journal.Services, later)
		if journal.Validate() == nil {
			t.Fatal("pending predecessor bypassed", phase)
		}
	}
	journal := serviceTestJournal(testServiceEffect(ServiceDirectory))
	journal.Services[0].Phase = EffectNotApplied
	for i := 1; i <= MaxFileEffects; i++ {
		file := testFileEffect()
		file.ID = fmt.Sprintf("effect-v1.%032x", i)
		file.Path = fmt.Sprintf("/private/client-%d/config.toml", i)
		file.CreatedAt, file.UpdatedAt = journal.UpdatedAt, journal.UpdatedAt
		journal.Effects = append(journal.Effects, file)
	}
	if journal.Validate() == nil {
		t.Fatal("combined retention budget exceeded")
	}
	journal.Effects = journal.Effects[:MaxFileEffects-1]
	if journal.Validate() != nil {
		t.Fatal("combined budget boundary rejected")
	}
	journal.Effects[0].ID = journal.Services[0].ID
	if journal.Validate() == nil {
		t.Fatal("cross-kind duplicate ID accepted")
	}
}

func FuzzServiceEffectJournalDecode(f *testing.F) {
	for _, action := range []ServiceAction{ServiceDirectory, ServiceFile, ServiceStart, ServiceStop} {
		raw, _ := json.Marshal(serviceTestJournal(testServiceEffect(action)))
		f.Add(raw)
	}
	f.Add([]byte(`{"service_effects":null}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		journal, err := ReadFileEffectJournal(bytes.NewReader(data))
		if err == nil && journal.Validate() != nil {
			t.Fatal("invalid service journal decoded")
		}
	})
}
