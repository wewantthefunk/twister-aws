package ec2

import (
	"context"
	"slices"
	"testing"
)

func TestDockerRunDetached_insertsEntrypointBeforeImage(t *testing.T) {
	var got []string
	orig := dockerExec
	defer func() { dockerExec = orig }()
	dockerExec = func(ctx context.Context, args ...string) ([]byte, error) {
		got = slices.Clone(args)
		return []byte("id\n"), nil
	}
	err := dockerRunDetached(context.Background(), "c1", "amazon/aws-cli:latest",
		[]string{"-c", "sleep infinity"}, nil, nil, nil, "/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	// find image name position; entrypoint must appear before it
	imgAt := -1
	epAt := -1
	for i := range got {
		switch got[i] {
		case "amazon/aws-cli:latest":
			imgAt = i
		case "--entrypoint":
			if i+1 < len(got) && got[i+1] == "/bin/sh" {
				epAt = i
			}
		}
	}
	if epAt < 0 || imgAt < 0 || epAt > imgAt {
		t.Fatalf("args: %v", got)
	}
}
