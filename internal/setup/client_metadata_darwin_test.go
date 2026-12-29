//go:build darwin

package setup

import (
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestDarwinPlainFileSecurityMetadata(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "fixture.json")
	if err := os.WriteFile(filename, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		t.Fatal(err)
	}
	var names [1024]byte
	count, xattrErr := unix.Flistxattr(int(file.Fd()), names[:])
	attributes := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	var buffer [256]byte
	_, _, errno := unix.Syscall6(unix.SYS_FGETATTRLIST, file.Fd(), uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0, 0)
	length := binary.LittleEndian.Uint32(buffer[:4])
	offset := binary.LittleEndian.Uint32(buffer[4:8])
	securityLength := binary.LittleEndian.Uint32(buffer[8:12])
	var entries uint32
	if offset+4+40 <= uint32(len(buffer)) {
		entries = binary.LittleEndian.Uint32(buffer[offset+4+36 : offset+4+40])
	}
	t.Logf("fixture metadata: xattr count=%d err=%v names=%q flags=%d syscall=%v length=%d offset=%d securityLength=%d entries=%d", count, xattrErr, names[:max(count, 0)], stat.Flags, errno, length, offset, securityLength, entries)
	if _, err := clientMetadata(int(file.Fd()), stat); err != nil {
		t.Fatal(err)
	}
}

func TestDarwinClientNativeAttributesArePreservedAndChangesConflict(t *testing.T) {
	files, target := clientFilesFixture(t, ClientClaudeDesktop, []byte(`{}`), 0o600)
	file, _ := os.Open(target.Path)
	if err := unix.Fsetxattr(int(file.Fd()), "com.example.excel-mcp-fixture", []byte("fixture-only"), 0); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	before, err := files.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	after, err := files.Publish(before, []byte(`{"ours":true}`))
	if err != nil || after.MetadataSHA256 != before.MetadataSHA256 {
		t.Fatal("native attributes lost", err)
	}
	file, _ = os.Open(target.Path)
	if err := unix.Fsetxattr(int(file.Fd()), "com.example.excel-mcp-fixture", []byte("concurrent"), 0); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if _, err := files.Publish(after, []byte(`{"later":true}`)); !errors.Is(err, ErrClientFileConflict) {
		t.Fatal("metadata change ignored", err)
	}
}

func TestDarwinClientACLAndFlagsRequireManualReview(t *testing.T) {
	for _, kind := range []string{"acl", "flags"} {
		files, target := clientFilesFixture(t, ClientClaudeDesktop, []byte(`{}`), 0o600)
		if kind == "acl" {
			// Only this disposable fixture is affected. Its parent remains 0700.
			if err := exec.Command("/bin/chmod", "+a", "everyone allow read", target.Path).Run(); err != nil {
				t.Fatal(err)
			}
		} else {
			file, _ := os.Open(target.Path)
			if err := unix.Fchflags(int(file.Fd()), unix.UF_NODUMP); err != nil {
				t.Fatal(err)
			}
			_ = file.Close()
		}
		if _, err := files.Read(target); !errors.Is(err, ErrClientMetadata) {
			t.Fatal("unsupported security metadata accepted", kind, err)
		}
	}
}
