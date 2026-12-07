package system

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediamtx-os/internal/execx"
)

func TestDetectBoard(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "model"), []byte("Raspberry Pi 4 Model B Rev 1.4\x00"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "compatible"), []byte("raspberrypi,4-model-b\x00brcm,bcm2711\x00"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "serial-number"), []byte("10000000abcd1234\x00"), 0o644)
	b := DetectBoard(dir)
	if b.Model != "Raspberry Pi 4 Model B Rev 1.4" || b.SoC != "bcm2711" || b.Serial != "10000000abcd1234" {
		t.Errorf("got %+v", b)
	}
	if got := socFromCompatible([]byte("raspberrypi,model-zero-2-w\x00brcm,bcm2837\x00")); got != "bcm2837" {
		t.Errorf("zero 2 w soc = %q", got)
	}
	if got := DetectBoard(t.TempDir()); got.SoC != "" {
		t.Errorf("empty dir: %+v", got)
	}
}

func TestProfiles(t *testing.T) {
	if p := ProfileFor("bcm2712"); p.Width != 1280 || p.Bitrate != 3_000_000 {
		t.Errorf("pi5 = %+v", p)
	}
	if p := ProfileFor("bcm2711"); p.Width != 1920 {
		t.Errorf("pi4 = %+v", p)
	}
	if p := ProfileFor("unknown"); p.Name != "generic" {
		t.Errorf("unknown = %+v", p)
	}
}

func TestUniqueHostname(t *testing.T) {
	if got := UniqueHostname("mediamtx", "10000000ABCD1234"); got != "mediamtx-1234" {
		t.Errorf("got %q", got)
	}
	if got := UniqueHostname("mediamtx", ""); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestDecodeThrottled(t *testing.T) {
	th := DecodeThrottled(0x10005)
	if !th.UnderVoltage || !th.Throttled || !th.UnderVoltageOccurred || th.ThrottledOccurred {
		t.Errorf("got %+v", th)
	}
}

func TestParseCameraList(t *testing.T) {
	out := `Available cameras
-----------------
0 : imx708 [4608x2592 10-bit RGGB] (/base/soc/i2c0mux/i2c@1/imx708@1a)
    Modes: 'SRGGB10_CSI2P' : 1536x864 [120.13 fps - (768, 432)/3072x1728 crop]
                             2304x1296 [56.03 fps - (0, 0)/4608x2592 crop]
                             4608x2592 [14.35 fps - (0, 0)/4608x2592 crop]

1 : ov5647 [2592x1944 10-bit GBRG] (/base/soc/i2c0mux/i2c@0/ov5647@36)
`
	cams := ParseCameraList(out)
	if len(cams) != 2 || cams[0].Sensor != "imx708" || cams[0].MaxWidth != 4608 || len(cams[0].Modes) != 3 || cams[1].Sensor != "ov5647" {
		t.Errorf("got %+v", cams)
	}
	if got := ParseCameraList("No cameras available!"); len(got) != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestHostEarly(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "etc"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "etc/hosts"), []byte("127.0.0.1\tlocalhost\n127.0.1.1\tmediamtx\n"), 0o644)
	h := &Host{Root: root, Run: &execx.Fake{}, Early: true}
	if err := h.SetHostname(context.Background(), "garage-cam"); err != nil {
		t.Fatal(err)
	}
	hosts, _ := os.ReadFile(filepath.Join(root, "etc/hosts"))
	if !strings.Contains(string(hosts), "127.0.1.1\tgarage-cam\n") || strings.Contains(string(hosts), "mediamtx") {
		t.Errorf("hosts = %q", hosts)
	}
	if h.CurrentHostname() != "garage-cam" {
		t.Errorf("hostname = %q", h.CurrentHostname())
	}
	if err := h.SetTimezone(context.Background(), "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	if h.CurrentTimezone() != "Europe/Berlin" {
		t.Errorf("tz = %q", h.CurrentTimezone())
	}
	if l, _ := os.Readlink(filepath.Join(root, "etc/localtime")); l != "/usr/share/zoneinfo/Europe/Berlin" {
		t.Errorf("localtime -> %q", l)
	}
}

func TestConfigureSSH(t *testing.T) {
	root := t.TempDir()
	run := &execx.Fake{Handler: func(c execx.Call) ([]byte, error) {
		if c.Name == "getent" {
			return []byte("admin:x:1001:1001::" + "/home/admin:/bin/bash\n"), nil
		}
		return nil, nil
	}}
	h := &Host{Root: root, Run: run}
	err := h.ConfigureSSH(context.Background(), &SSH{User: "admin", Keys: []string{"ssh-ed25519 AAAA me"}})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := os.ReadFile(filepath.Join(root, "home/admin/.ssh/authorized_keys"))
	if err != nil || string(keys) != "ssh-ed25519 AAAA me\n" {
		t.Errorf("authorized_keys = %q, %v", keys, err)
	}
	cmds := strings.Join(run.Commands(), "\n")
	for _, want := range []string{"usermod --password * admin", "systemctl enable ssh.service", "systemctl start --no-block ssh.service"} {
		if !strings.Contains(cmds, want) {
			t.Errorf("missing %q in:\n%s", want, cmds)
		}
	}
	run2 := &execx.Fake{}
	h2 := &Host{Root: root, Run: run2}
	_ = h2.ConfigureSSH(context.Background(), &SSH{User: "bob", Password: "secret123"})
	for _, c := range run2.Calls {
		if c.Name == "chpasswd" && string(c.Stdin) != "bob:secret123\n" {
			t.Errorf("chpasswd stdin = %q", c.Stdin)
		}
		for _, a := range c.Args {
			if strings.Contains(a, "secret123") {
				t.Errorf("password leaked into argv: %v", c)
			}
		}
	}
}
