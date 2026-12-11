package sys

import "testing"

func TestTheFakeProgramsSayWhatTheyCannotDo(t *testing.T) {
	f := NewFake()
	f.AddUser("alice", 1001, "/home/alice")
	f.Install("/data/work.img", "", 0o600)
	for _, c := range []struct {
		account string
		line    []string
		out     string
		err     string
	}{
		{line: []string{"frobnicate", "--now"}, err: "fake: frobnicate is not simulated"},
		{line: []string{"id", "-u", "alice"}, err: "fake: id is not simulated"},
		{line: []string{"id", "-nG", "bob"}, err: "id: 'bob': no such user"},
		{line: []string{"id", "-nG", "alice"}, out: "alice\n"},
		{line: []string{"mkfs.xfs", "-f", "/data/none.img"}, err: "mkfs.xfs: cannot open /data/none.img"},
		{line: []string{"mkfs.xfs", "/data"}, err: "mkfs.xfs: cannot open /data"},
		{line: []string{"truncate", "-s", "xG", "/data/work.img"}, err: `strconv.ParseInt: parsing "x": invalid syntax`},
		{line: []string{"truncate", "-s", "5G", "/data/none.img"}, err: "truncate: /data/none.img: no such file"},
		{line: []string{"umount", "/mnt"}, err: "umount: not mounted"},
		{line: []string{"pkill", "-KILL", "-u", "alice"}, err: "pkill: exit status 1"},
		{line: []string{"userdel", "bob"}, err: "userdel: user 'bob' does not exist"},
		{line: []string{"groupdel", "nogroup"}, err: "groupdel: group 'nogroup' does not exist"},
		{line: []string{"systemctl"}, err: "systemctl: no command"},
		{account: "alice", line: []string{"systemctl", "--user"}, err: "systemctl: no command"},
		{line: []string{"systemctl", "mask", "x.service"}, err: "fake: systemctl [mask x.service] is not simulated"},
		{account: "alice", line: []string{"systemctl", "--user", "link", "/opt/units/cbe-agent.service"}},
		{account: "alice", line: []string{"systemctl", "--user", "link", "/opt/units/cbe-agent.service"}},
	} {
		out, err := f.RunAs(c.account, nil, c.line[0], c.line[1:]...)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if out != c.out || got != c.err {
			t.Errorf("%s %q: %q %q, want %q %q", c.account, c.line, out, got, c.out, c.err)
		}
	}
	link := f.Stat("/home/alice/.config/systemd/user/cbe-agent.service")
	if !link.IsLink || link.Target != "/opt/units/cbe-agent.service" {
		t.Fatalf("a user unit is linked in the account's folder of units: %+v", link)
	}
	if last := f.Calls[len(f.Calls)-1]; last != "[alice] systemctl --user link /opt/units/cbe-agent.service" {
		t.Fatalf("the last call is %q", last)
	}
}
