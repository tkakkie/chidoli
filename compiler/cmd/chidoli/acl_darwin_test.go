package main

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Rule 16.4 permits the fallback only on volumes without ACL support.
func TestDarwinVolumeSupportsACLs(t *testing.T) {
	file, err := os.OpenFile(filepath.Join(t.TempDir(), "source.chi"), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if absent, err := volumeHasNoACLs(file); absent || err != nil {
		t.Fatalf("volumeHasNoACLs = (%v, %v), want (false, nil)", absent, err)
	}
}

// Rule 16.4 refuses replacement when the source ACL cannot be determined.
func TestDarwinACLRequestErrors(t *testing.T) {
	for _, tc := range []struct {
		name           string
		requestErr     syscall.Errno
		retryErr       syscall.Errno
		aclOmitted     bool
		volumeLacksACL bool
		volumeErr      error
		wantVolume     bool
		wantErr        error
	}{
		{name: "permission denied", requestErr: syscall.EACCES, volumeLacksACL: true, wantErr: syscall.EACCES},
		{name: "invalid request", requestErr: syscall.EINVAL, retryErr: syscall.EINVAL, volumeLacksACL: true, wantErr: syscall.EINVAL},
		{name: "missing attribute on ACL volume", requestErr: syscall.EINVAL, aclOmitted: true, wantVolume: true, wantErr: syscall.EINVAL},
		{name: "missing attribute on volume without ACLs", requestErr: syscall.EINVAL, aclOmitted: true, volumeLacksACL: true, wantVolume: true},
		{name: "invalid reply", requestErr: syscall.EINVAL, volumeLacksACL: true, wantErr: syscall.EINVAL},
		{name: "unsupported on volume without ACLs", requestErr: syscall.ENOTSUP, volumeLacksACL: true, wantVolume: true},
		{name: "failed volume check", requestErr: syscall.EOPNOTSUPP, volumeErr: syscall.EIO, wantVolume: true, wantErr: syscall.EIO},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkedVolume := false
			present, err := readDarwinACL(nil, func(_ *os.File, common uint32, buf []byte) syscall.Errno {
				switch common {
				case attrExtendedSecurity:
					return tc.requestErr
				case attrExtendedSecurity | attrReturned:
					if tc.aclOmitted {
						binary.NativeEndian.PutUint32(buf[:4], 32)
						binary.NativeEndian.PutUint32(buf[4:8], attrReturned)
					}
					return tc.retryErr
				default:
					t.Fatalf("unexpected attribute bitmap %#x", common)
					return 0
				}
			}, func(_ *os.File) (bool, error) {
				checkedVolume = true
				return tc.volumeLacksACL, tc.volumeErr
			})
			if present || !errors.Is(err, tc.wantErr) || checkedVolume != tc.wantVolume {
				t.Errorf("ACL present = %v, error = %v, volume checked = %v, want false, %v, %v",
					present, err, checkedVolume, tc.wantErr, tc.wantVolume)
			}
		})
	}
}
