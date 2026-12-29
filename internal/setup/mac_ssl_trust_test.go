package setup

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type macTrustFixture struct {
	mu           sync.Mutex
	current      MacTrustObservation
	reply        *MacTrustObservation
	observeErr   error
	applyErr     error
	observations int
	writes       int
	applyHook    func(TrustTarget, TrustProof, TrustConsent)
	observeHook  func()
}

func cloneMacObservation(value MacTrustObservation) MacTrustObservation {
	value.Rules = append([]MacTrustRule(nil), value.Rules...)
	return value
}

func (native *macTrustFixture) Observe(context.Context, TrustTarget) (MacTrustObservation, error) {
	native.mu.Lock()
	defer native.mu.Unlock()
	native.observations++
	if native.observeHook != nil {
		native.observeHook()
	}
	return cloneMacObservation(native.current), native.observeErr
}

func (native *macTrustFixture) AuthorizeAndApplySSL(ctx context.Context, target TrustTarget, before TrustProof, consent TrustConsent) (MacTrustObservation, error) {
	native.mu.Lock()
	defer native.mu.Unlock()
	if ctx.Err() != nil {
		return MacTrustObservation{}, ctx.Err()
	}
	native.writes++
	if native.applyHook != nil {
		native.applyHook(target, before, consent)
	}
	if native.applyErr != nil {
		return MacTrustObservation{}, native.applyErr
	}
	native.current = macTrustedObservation(target)
	if before.CertificatePresent {
		native.current.Proof.CertificateIdentity = before.CertificateIdentity
	}
	if native.reply != nil {
		return cloneMacObservation(*native.reply), nil
	}
	return cloneMacObservation(native.current), nil
}

func macTrustedObservation(target TrustTarget) MacTrustObservation {
	return MacTrustObservation{Fingerprint: target.Fingerprint, UserID: target.UserID, Domain: "user",
		Proof: TrustProof{CertificatePresent: true, CertificateIdentity: "native:certificate", RecordPresent: true,
			RecordIdentity: "native:record", RecordSHA256: strings.Repeat("d", 64)},
		Rules: []MacTrustRule{{Policy: "ssl", Server: true, Hostname: "127.0.0.1", Result: "trustRoot"}}, SystemSSLVerified: true}
}

func macAdapterFixture(t *testing.T) (*MacSSLTrustAdapter, *macTrustFixture) {
	t.Helper()
	effect := testTrustEffect()
	native := &macTrustFixture{current: MacTrustObservation{Fingerprint: effect.Target.Fingerprint, UserID: effect.Target.UserID, Domain: "user"}}
	adapter, err := NewMacSSLTrustAdapter(testPlatform(), effect.Target, effect.Consent, testNow, native)
	if err != nil {
		t.Fatal(err)
	}
	return adapter, native
}

func TestMacSSLTrustExactNativePolicyAndImportedOnly(t *testing.T) {
	target := testTrustEffect().Target
	good := macTrustedObservation(target)
	proof, err := macSSLTrustProof(target, good)
	if err != nil || !proof.NarrowSSL || !proof.valid() {
		t.Fatal("exact native SSL evidence rejected", proof, err)
	}
	for name, mutate := range map[string]func(*MacTrustObservation){
		"import only": func(v *MacTrustObservation) {
			v.Proof.RecordPresent = false
			v.Proof.RecordIdentity = ""
			v.Proof.RecordSHA256 = ""
			v.Rules = nil
		},
		"not effective":            func(v *MacTrustObservation) { v.SystemSSLVerified = false },
		"always trust empty array": func(v *MacTrustObservation) { v.Rules = nil },
		"two policies":             func(v *MacTrustObservation) { v.Rules = append(v.Rules, MacTrustRule{Policy: "basic"}) },
		"basic purpose":            func(v *MacTrustObservation) { v.Rules[0].Policy = "basic" },
		"client ssl":               func(v *MacTrustObservation) { v.Rules[0].Server = false },
		"no hostname":              func(v *MacTrustObservation) { v.Rules[0].Hostname = "" },
		"dns hostname":             func(v *MacTrustObservation) { v.Rules[0].Hostname = "localhost" },
		"external hostname":        func(v *MacTrustObservation) { v.Rules[0].Hostname = "outside.invalid" },
		"trust as root":            func(v *MacTrustObservation) { v.Rules[0].Result = "trustAsRoot" },
		"denied":                   func(v *MacTrustObservation) { v.Rules[0].Result = "deny" },
		"application override":     func(v *MacTrustObservation) { v.Rules[0].ApplicationBound = true },
		"key usage override":       func(v *MacTrustObservation) { v.Rules[0].KeyUsageBound = true },
		"allowed error":            func(v *MacTrustObservation) { v.Rules[0].AllowedError = true },
		"unknown constraints":      func(v *MacTrustObservation) { v.Rules[0].OtherConstraints = true },
	} {
		t.Run(name, func(t *testing.T) {
			value := cloneMacObservation(good)
			mutate(&value)
			before := cloneMacObservation(value)
			proof, err := macSSLTrustProof(target, value)
			if err != nil || proof.NarrowSSL || !reflect.DeepEqual(before, value) {
				t.Fatal("unsafe native settings became trust or were changed", proof, err)
			}
		})
	}
}

func TestMacSSLTrustRejectsUnboundOrMalformedNativeEvidence(t *testing.T) {
	target := testTrustEffect().Target
	for name, mutate := range map[string]func(*MacTrustObservation){
		"fingerprint":                  func(v *MacTrustObservation) { v.Fingerprint = strings.Repeat("e", 64) },
		"userid":                       func(v *MacTrustObservation) { v.UserID++ },
		"admin domain":                 func(v *MacTrustObservation) { v.Domain = "admin" },
		"other domain record":          func(v *MacTrustObservation) { v.ForeignDomainRecord = true },
		"claimed verdict":              func(v *MacTrustObservation) { v.Proof.NarrowSSL = true },
		"missing certificate identity": func(v *MacTrustObservation) { v.Proof.CertificateIdentity = "" },
		"missing record digest":        func(v *MacTrustObservation) { v.Proof.RecordSHA256 = "" },
		"oversized identity":           func(v *MacTrustObservation) { v.Proof.RecordIdentity = strings.Repeat("a", 129) },
		"too many rules":               func(v *MacTrustObservation) { v.Rules = make([]MacTrustRule, 17) },
		"rules without record": func(v *MacTrustObservation) {
			v.Proof.RecordPresent = false
			v.Proof.RecordIdentity = ""
			v.Proof.RecordSHA256 = ""
		},
		"verified without certificate": func(v *MacTrustObservation) { v.Proof = TrustProof{}; v.Rules = nil },
	} {
		t.Run(name, func(t *testing.T) {
			value := macTrustedObservation(target)
			mutate(&value)
			if _, err := macSSLTrustProof(target, value); err == nil {
				t.Fatal("unbound native evidence accepted")
			}
		})
	}
}

func TestMacSSLTrustConsentPreflightAndIndependentReceipt(t *testing.T) {
	for _, mode := range []string{"success", "existing import", "native denial", "partial import", "ineffective import", "stale reply", "changed record", "changed certificate", "cancelled", "expired before", "expired during observation", "expired during authorisation", "observation error"} {
		t.Run(mode, func(t *testing.T) {
			adapter, native := macAdapterFixture(t)
			before := TrustProof{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "existing import":
				before = TrustProof{CertificatePresent: true, CertificateIdentity: "native:existing-certificate"}
				native.current.Proof = before
			case "native denial", "partial import":
				native.applyErr = errors.New("private password/authentication details must not escape")
				native.applyHook = func(TrustTarget, TrustProof, TrustConsent) {
					if mode == "partial import" {
						native.current.Proof = TrustProof{CertificatePresent: true, CertificateIdentity: "native:partial"}
					}
				}
			case "ineffective import":
				reply := macTrustedObservation(adapter.target)
				reply.SystemSSLVerified = false
				native.reply = &reply
			case "stale reply":
				reply := macTrustedObservation(adapter.target)
				reply.Proof.RecordIdentity = "native:stale"
				native.reply = &reply
			case "changed record":
				native.current = macTrustedObservation(adapter.target)
				native.current.Rules = nil // Broad record is preserved, not rewritten.
			case "changed certificate":
				native.current.Proof = TrustProof{CertificatePresent: true, CertificateIdentity: "native:foreign"}
			case "cancelled":
				cancel()
			case "expired before":
				adapter.clock = func() time.Time { return adapter.target.NotAfter }
			case "expired during observation":
				now := testNow()
				adapter.clock = func() time.Time { return now }
				native.observeHook = func() { now = adapter.target.NotAfter }
			case "expired during authorisation":
				now := testNow()
				adapter.clock = func() time.Time { return now }
				native.applyHook = func(TrustTarget, TrustProof, TrustConsent) { now = adapter.target.NotAfter }
			case "observation error":
				native.observeErr = errors.New("private native certificate details")
			}
			var received bool
			previousHook := native.applyHook
			native.applyHook = func(target TrustTarget, nativeBefore TrustProof, consent TrustConsent) {
				received = true
				if target != adapter.target || nativeBefore != before || consent != adapter.consent {
					t.Fatal("native boundary received a different approved capability")
				}
				if previousHook != nil {
					previousHook(target, nativeBefore, consent)
				}
			}
			after, err := adapter.ApplySSL(ctx, before)
			success := mode == "success" || mode == "existing import"
			if success != (err == nil) || success && (!after.NarrowSSL || native.observations != 2 || native.writes != 1 || !received) {
				t.Fatal(mode, after, err, native.observations, native.writes)
			}
			if err != nil && strings.Contains(err.Error(), "private") {
				t.Fatal("native details escaped")
			}
			if mode == "native denial" || mode == "partial import" || mode == "ineffective import" || mode == "stale reply" || mode == "expired during authorisation" {
				if !errors.Is(err, ErrTrustOutcome) || native.writes != 1 {
					t.Fatal("uncertain native operation retried or became success", err, native.writes)
				}
			} else if !success && native.writes != 0 {
				t.Fatal("failed preflight invoked native authorisation/write")
			}
		})
	}
}

func TestMacSSLTrustConstructorConsentAndHistoricalObservation(t *testing.T) {
	effect := testTrustEffect()
	for _, mode := range []string{"wrong target", "future approval", "expired", "wrong user", "wrong platform", "nil clock", "nil native"} {
		t.Run(mode, func(t *testing.T) {
			platform, consent := testPlatform(), effect.Consent
			clock := testNow
			var native MacSSLTrustNative = &macTrustFixture{}
			switch mode {
			case "wrong target":
				consent.Target.Hostname = "localhost"
			case "future approval":
				consent.ApprovedAt = testNow().Add(time.Second)
			case "expired":
				clock = func() time.Time { return effect.Target.NotAfter }
			case "wrong user":
				platform.UserID++
			case "wrong platform":
				platform.OS = "linux"
			case "nil clock":
				clock = nil
			case "nil native":
				native = nil
			}
			if _, err := NewMacSSLTrustAdapter(platform, effect.Target, consent, clock, native); err == nil {
				t.Fatal("invalid native authority accepted")
			}
		})
	}
	adapter, native := macAdapterFixture(t)
	native.current = macTrustedObservation(adapter.target)
	adapter.clock = func() time.Time { return effect.Target.NotAfter.Add(time.Hour) }
	if proof, err := adapter.Observe(context.Background()); err != nil || !proof.NarrowSSL || native.writes != 0 {
		t.Fatal("read-only historical observation lost or mutated evidence", proof, err)
	}
	if _, err := adapter.ApplySSL(context.Background(), TrustProof{}); !errors.Is(err, ErrTrustConsent) {
		t.Fatal("expired approval granted native write authority")
	}
	var nilAdapter *MacSSLTrustAdapter
	if nilAdapter.Target() != (TrustTarget{}) {
		t.Fatal("nil target")
	}
	if _, err := nilAdapter.Observe(context.Background()); !errors.Is(err, ErrTrustUnavailable) {
		t.Fatal(err)
	}
	if _, err := nilAdapter.ApplySSL(context.Background(), TrustProof{}); !errors.Is(err, ErrTrustConsent) {
		t.Fatal(err)
	}
}
