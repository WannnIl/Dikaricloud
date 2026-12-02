package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCommandLineUsageBeforeLogin(t *testing.T) {
	for _, args := range [][]string{{"unknown"}, {"--unknown"}, {"setup", "extra"}, {"-interval", "1s"}, {"-drive", "C:"}, {"-mode", "bad"}, {"-mode", "stream", "-once"}, {"-cache-mib", "0"}, {"-cache-mib", "1099511627776"}} {
		if err := dispatch(context.Background(), args); !errors.Is(err, errUsage) {
			t.Errorf("dispatch(%q) = %v, want usage error before reading credentials", args, err)
		}
	}
	var short, full bytes.Buffer
	printManual(&short, false)
	printManual(&full, true)
	if !strings.Contains(short.String(), "--man") || !strings.Contains(full.String(), "CONTOH POWERSHELL") || !strings.HasPrefix(full.String(), short.String()) {
		t.Fatal("short and extended help are inconsistent")
	}
}

func TestServerAddressForPC(t *testing.T) {
	for _, address := range []string{"https://drive.example.test", "https://192.168.10.2", "http://localhost:8090", "http://127.0.0.1:8090", "http://[::1]:8090"} {
		if _, err := newClient(address); err != nil {
			t.Errorf("%s: %v", address, err)
		}
	}
	for _, address := range []string{"http://drive.example.test", "http://192.168.10.2", "http://localhost.example.test", "https://user:pass@server.test"} {
		if _, err := newClient(address); err == nil {
			t.Errorf("unexpectedly accepted server %s", address)
		}
	}
}

func TestStopAfterInterruptedMount(t *testing.T) {
	i := isolatedInstall(t)
	root := temporaryDriveRoot(t)
	m := temporaryDrive(t, root, "")
	if err := i.save(installedConfig{Dir: root, UserID: "test-user", Token: "test-session"}); err != nil {
		t.Fatal(err)
	}
	// A worker could disappear before its normal exit handler runs.
	if err := i.stopAndRelease(); err != nil {
		t.Fatal(err)
	}
	assertDriveVisible(t, m.letter, false)
}
