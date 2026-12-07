package system

import (
	"bufio"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// Info is a snapshot of system health for the dashboard.
type Info struct {
	UptimeSec    float64   `json:"uptimeSec"`
	Load1        float64   `json:"load1"`
	CPUs         int       `json:"cpus"`
	MemTotalKB   uint64    `json:"memTotalKB"`
	MemAvailKB   uint64    `json:"memAvailKB"`
	DiskTotalB   uint64    `json:"diskTotalB"`
	DiskFreeB    uint64    `json:"diskFreeB"`
	TempC        *float64  `json:"tempC,omitempty"`
	Throttled    *Throttle `json:"throttled,omitempty"`
	Addresses    []Address `json:"addresses"`
	Hostname     string    `json:"hostname"`
	KernelRel    string    `json:"kernel"`
	OSPrettyName string    `json:"os"`
}

// Throttle decodes the firmware's get_throttled bit field.
type Throttle struct {
	Raw                  uint32 `json:"raw"`
	UnderVoltage         bool   `json:"underVoltage"`
	Throttled            bool   `json:"throttled"`
	SoftTempLimit        bool   `json:"softTempLimit"`
	UnderVoltageOccurred bool   `json:"underVoltageOccurred"`
	ThrottledOccurred    bool   `json:"throttledOccurred"`
}

// Address is an IP address of a network interface.
type Address struct {
	Iface string `json:"iface"`
	IP    string `json:"ip"`
	CIDR  string `json:"cidr"`
	IPv6  bool   `json:"ipv6"`
}

// Paths used by Collect; variables for tests.
var (
	procUptime   = "/proc/uptime"
	procLoadavg  = "/proc/loadavg"
	procMeminfo  = "/proc/meminfo"
	thermalTemp  = "/sys/class/thermal/thermal_zone0/temp"
	throttledSys = "/sys/devices/platform/soc/soc:firmware/get_throttled"
	osRelease    = "/etc/os-release"
	kernelRel    = "/proc/sys/kernel/osrelease"
)

// Collect gathers system information. Missing sources are skipped.
func Collect() Info {
	var in Info
	if b, err := os.ReadFile(procUptime); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			in.UptimeSec, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	if b, err := os.ReadFile(procLoadavg); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			in.Load1, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	in.CPUs = numCPU()
	in.MemTotalKB, in.MemAvailKB = meminfo()
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err == nil {
		in.DiskTotalB = uint64(st.Blocks) * uint64(st.Bsize)
		in.DiskFreeB = uint64(st.Bavail) * uint64(st.Bsize)
	}
	if b, err := os.ReadFile(thermalTemp); err == nil {
		if v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil {
			t := v / 1000
			in.TempC = &t
		}
	}
	if b, err := os.ReadFile(throttledSys); err == nil {
		if v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 16, 32); err == nil {
			th := DecodeThrottled(uint32(v))
			in.Throttled = &th
		}
	}
	in.Addresses = Addresses()
	in.Hostname, _ = os.Hostname()
	if b, err := os.ReadFile(kernelRel); err == nil {
		in.KernelRel = strings.TrimSpace(string(b))
	}
	in.OSPrettyName = osReleaseField(osRelease, "PRETTY_NAME")
	return in
}

// DecodeThrottled decodes vcgencmd get_throttled bits.
func DecodeThrottled(v uint32) Throttle {
	return Throttle{
		Raw:                  v,
		UnderVoltage:         v&0x1 != 0,
		Throttled:            v&0x4 != 0,
		SoftTempLimit:        v&0x8 != 0,
		UnderVoltageOccurred: v&0x10000 != 0,
		ThrottledOccurred:    v&0x40000 != 0,
	}
}

func numCPU() int {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return 0
	}
	return strings.Count(string(b), "processor\t:")
}

func meminfo() (total, avail uint64) {
	f, err := os.Open(procMeminfo)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v, _ := strconv.ParseUint(fields[1], 10, 64)
		switch fields[0] {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			avail = v
		}
	}
	return total, avail
}

// Addresses lists non-loopback interface addresses (link-local IPv6 omitted).
func Addresses() []Address {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []Address
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, Address{Iface: ifc.Name, IP: ipn.IP.String(), CIDR: ipn.String(), IPv6: ipn.IP.To4() == nil})
		}
	}
	return out
}

// osReleaseField reads one KEY="value" field of an os-release style file.
func osReleaseField(path, key string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return ParseOSRelease(b)[key]
}

// ParseOSRelease parses os-release style KEY=value lines.
func ParseOSRelease(b []byte) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		if uq, err := strconv.Unquote(v); err == nil {
			v = uq
		} else {
			v = strings.Trim(v, `"'`)
		}
		m[k] = v
	}
	return m
}

// Release is the content of /etc/mediamtx-os-release.
type Release struct {
	Version         string `json:"version"`
	MediaMTXVersion string `json:"mediamtxVersion"`
	Arch            string `json:"arch"`
	GitSHA          string `json:"gitSha"`
	BuildDate       string `json:"buildDate"`
	DefaultHostname string `json:"defaultHostname"`
	RepoURL         string `json:"repoUrl"`
}

// ReadRelease reads the build description file.
func ReadRelease(path string) Release {
	b, err := os.ReadFile(path)
	if err != nil {
		return Release{Version: "dev", DefaultHostname: "mediamtx"}
	}
	m := ParseOSRelease(b)
	r := Release{
		Version: m["VERSION"], MediaMTXVersion: m["MEDIAMTX_VERSION"], Arch: m["ARCH"],
		GitSHA: m["GIT_SHA"], BuildDate: m["BUILD_DATE"], DefaultHostname: m["DEFAULT_HOSTNAME"], RepoURL: m["REPO_URL"],
	}
	if r.DefaultHostname == "" {
		r.DefaultHostname = "mediamtx"
	}
	return r
}
