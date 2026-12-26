package initialization

import (
	"net"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/fatih/color"

	"github.com/ciliverse/cilikube"
)

// DisplayServerInfo prints service startup information, including local/LAN addresses, mode, version, Go version, startup time, etc.
func DisplayServerInfo(serverAddr, mode string) {
	version := cilikube.Version()
	goVersion := runtime.Version()
	buildTime := cilikube.BuildTime
	hostname, _ := os.Hostname()
	// Set to Beijing time (UTC+8)
	loc, err := time.LoadLocation("Asia/Shanghai")
	var startTime string
	if err == nil {
		startTime = time.Now().In(loc).Format("2006-01-02 15:04:05 MST")
	} else {
		startTime = time.Now().Format("2006-01-02 15:04:05")
	}
	color.Cyan("🚀 CiliKube Server is running!")
	color.Green("   ➜  Local:       %s", localURL(serverAddr))
	color.Green("   ➜  Network:     %s", networkURL(serverAddr))
	color.Yellow("  ➜  Mode:        %s", mode)
	color.Magenta("  ➜  Version:     %s", version)
	color.Cyan("   ➜  Go Version:   %s", goVersion)
	color.Cyan("   ➜  Hostname:     %s", hostname)
	color.Cyan("   ➜  Start Time:   %s", startTime)
	if buildTime != "" && buildTime != "unknown" {
		color.Cyan("   ➜  Build Time:   %s", buildTime)
	}
	color.White("-------------------------------------------------")
}

// getLocalIP gets the first non-loopback IPv4 address of the local machine, commonly used for LAN access
func getLocalIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "unknown"
	}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok && !ipNet.IP.IsLoopback() && ipNet.IP.To4() != nil {
			return ipNet.IP.String()
		}
	}
	return "unknown"
}

// localURL prints the address operators should open. A bare ":8080" means all
// interfaces; a host that is already in serverAddr must not be prefixed again.
func localURL(serverAddr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(serverAddr))
	if err != nil || port == "" {
		if strings.HasPrefix(serverAddr, ":") {
			return "http://127.0.0.1" + serverAddr
		}
		return "http://" + serverAddr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return "http://" + net.JoinHostPort("127.0.0.1", port)
	}
	return "http://" + net.JoinHostPort(host, port)
}

func networkURL(serverAddr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(serverAddr))
	if err != nil || port == "" {
		return "http://" + getLocalIP() + serverAddr
	}
	if host == "127.0.0.1" || host == "localhost" || host == "::1" {
		return "loopback only"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return "http://" + net.JoinHostPort(getLocalIP(), port)
	}
	return "http://" + net.JoinHostPort(host, port)
}
