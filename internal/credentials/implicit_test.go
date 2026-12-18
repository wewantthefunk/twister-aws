package credentials

import (
	"testing"
)

func TestImplicitEC2InstanceKeys_defaults(t *testing.T) {
	t.Setenv("TWISTER_EC2_IMPLICIT_ACCESS_KEY_ID", "")
	t.Setenv("TWISTER_EC2_IMPLICIT_SECRET_ACCESS_KEY", "")
	ak, sk := ImplicitEC2InstanceKeys()
	if ak != "TWISTER_ID" || sk != "TWISTER_SECRET" {
		t.Fatalf("got %q %q", ak, sk)
	}
}

func TestImplicitEC2InstanceKeys_envOverride(t *testing.T) {
	t.Setenv("TWISTER_EC2_IMPLICIT_ACCESS_KEY_ID", "AKCUSTOM")
	t.Setenv("TWISTER_EC2_IMPLICIT_SECRET_ACCESS_KEY", "SECRETCUSTOM")
	ak, sk := ImplicitEC2InstanceKeys()
	if ak != "AKCUSTOM" || sk != "SECRETCUSTOM" {
		t.Fatalf("got %q %q", ak, sk)
	}
}
