package launch

import (
	"net"
	"strings"
	"testing"

	"aperture/internal/api"
)

func TestLaunchSuppliesUISecretAndReleasesFailedStartup(t *testing.T) {
	secret := strings.Repeat("s", 32)
	t.Setenv("APERTURE_UI_SECRET", secret)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	options := api.Options{DataDir: t.TempDir()}
	if _, err := Start(options, listener.Addr().(*net.TCPAddr).Port); err == nil {
		t.Fatal("startup accepted an occupied port")
	}
	service, err := Start(options, 0)
	if err != nil {
		t.Fatal("failed startup retained the workspace lock:", err)
	}
	if !strings.HasSuffix(service.Server.LaunchURL(service.URL), "#bootstrap="+secret) {
		t.Error("launch did not pass the supplied UI secret")
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
}
