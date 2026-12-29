//go:build windows

package winsetup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// UserTrust is the "Trusted Root Certification Authorities" list of the current
// user. Windows shows its own confirmation when a certificate is added to it or
// removed from it, and no administrator rights are involved.
type UserTrust struct{}

func openUserRoots() (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString("Root")
	if err != nil {
		return 0, err
	}
	return windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM_W, 0, 0, windows.CERT_SYSTEM_STORE_CURRENT_USER, uintptr(unsafe.Pointer(name)))
}

// find returns a certificate context which the caller must release.
func (UserTrust) find(store windows.Handle, fingerprint string) (*windows.CertContext, error) {
	var current *windows.CertContext
	for {
		next, err := windows.CertEnumCertificatesInStore(store, current) // Releases the previous one.
		if next == nil {
			if err == nil || errors.Is(err, windows.Errno(windows.CRYPT_E_NOT_FOUND)) || errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return nil, nil
			}
			return nil, err
		}
		current = next
		sum := sha256.Sum256(unsafe.Slice(current.EncodedCert, current.Length))
		if hex.EncodeToString(sum[:]) == fingerprint {
			return current, nil
		}
	}
}

func (trust UserTrust) Installed(fingerprint string) (bool, error) {
	store, err := openUserRoots()
	if err != nil {
		return false, err
	}
	defer windows.CertCloseStore(store, 0)
	found, err := trust.find(store, fingerprint)
	if found == nil || err != nil {
		return false, err
	}
	return true, windows.CertFreeCertificateContext(found)
}

func declined(err error) error {
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return ErrDeclined
	}
	return err
}

func (UserTrust) Add(certificate []byte) error {
	block, _ := pem.Decode(certificate)
	if block == nil || block.Type != "CERTIFICATE" || len(block.Bytes) == 0 {
		return errors.New("the certificate cannot be read")
	}
	context, err := windows.CertCreateCertificateContext(windows.X509_ASN_ENCODING, &block.Bytes[0], uint32(len(block.Bytes)))
	if err != nil {
		return err
	}
	defer windows.CertFreeCertificateContext(context)
	store, err := openUserRoots()
	if err != nil {
		return err
	}
	defer windows.CertCloseStore(store, 0)
	return declined(windows.CertAddCertificateContextToStore(store, context, windows.CERT_STORE_ADD_NEW, nil))
}

func (trust UserTrust) Remove(fingerprint string) error {
	store, err := openUserRoots()
	if err != nil {
		return err
	}
	defer windows.CertCloseStore(store, 0)
	found, err := trust.find(store, fingerprint)
	if found == nil || err != nil {
		return err
	}
	return declined(windows.CertDeleteCertificateFromStore(found)) // Releases it, too.
}
