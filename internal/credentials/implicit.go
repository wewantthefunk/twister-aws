package credentials

import (
	"os"
	"strings"
)

const (
	defaultImplicitAccessKeyID = "TWISTER_ID"
	defaultImplicitSecretKey   = "TWISTER_SECRET"
)

// ImplicitEC2InstanceKeys returns the access key id and secret Twister always accepts for SigV4
// (in addition to credentials.csv) and injects into EC2 emulator containers when those
// variables are not already set in merged AMI / server env. Defaults are TWISTER_ID and
// TWISTER_SECRET for a simple “instance in AWS” mental model.
//
// Override with TWISTER_EC2_IMPLICIT_ACCESS_KEY_ID and TWISTER_EC2_IMPLICIT_SECRET_ACCESS_KEY.
func ImplicitEC2InstanceKeys() (accessKeyID, secretAccessKey string) {
	ak := strings.TrimSpace(os.Getenv("TWISTER_EC2_IMPLICIT_ACCESS_KEY_ID"))
	if ak == "" {
		ak = defaultImplicitAccessKeyID
	}
	sk := strings.TrimSpace(os.Getenv("TWISTER_EC2_IMPLICIT_SECRET_ACCESS_KEY"))
	if sk == "" {
		sk = defaultImplicitSecretKey
	}
	return ak, sk
}
