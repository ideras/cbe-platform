//go:build linux

package sys

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestAProgramRunAsAnotherAccountDoesNotRunFromWhereTheAdministratorIs(t *testing.T) {
	cmd := asAccount("cbe-runner", []string{"XDG_RUNTIME_DIR=/run/user/1001"}, "podman", []string{"ps", "-q"})
	if cmd.Dir != "/" {
		t.Errorf("it runs from %q: the account may not be able to enter the administrator's folder", cmd.Dir)
	}
	want := []string{"runuser", "-u", "cbe-runner", "--", "env", "XDG_RUNTIME_DIR=/run/user/1001", "podman", "ps", "-q"}
	if filepath.Base(cmd.Args[0]) != "runuser" || !reflect.DeepEqual(cmd.Args, want) {
		t.Errorf("the command is %v, want %v", cmd.Args, want)
	}
}
