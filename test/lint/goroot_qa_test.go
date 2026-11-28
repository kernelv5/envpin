package lint

import (
	"os"
	"testing"
)

func TestGorootEnv(t *testing.T) { t.Logf("GOROOT env set by go test: %q", os.Getenv("GOROOT")) }
