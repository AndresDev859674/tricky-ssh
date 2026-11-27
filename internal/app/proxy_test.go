package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStartProxyCustom(t *testing.T) {
	t.Setenv("TRICKY_PROXY_URL", "https://tunnel.example.com")
	proxy, err := startProxy(context.Background(), "custom", 8000, "https://tunnel.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if proxy == nil || proxy.url != "https://tunnel.example.com" || proxy.done != nil {
		t.Fatalf("unexpected proxy: %+v", proxy)
	}
}

func TestStartProxyRequiresURL(t *testing.T) {
	if _, err := startProxy(context.Background(), "custom", 8000, ""); err == nil {
		t.Fatal("expected an error for a custom proxy without a URL")
	}
}

func TestStartProxyOnionRequiresTor(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := startProxy(context.Background(), "onion", 8000, ""); err == nil {
		t.Fatal("expected an error when tor is not installed")
	}
}

func TestStartProxyOnionWithFakeTor(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
config=""
while [ "$#" -gt 0 ]; do
    if [ "$1" = "-f" ]; then
        config="$2"
        shift 2
    else
        shift
    fi
done
hidden=$(sed -n 's/^HiddenServiceDir //p' "$config")
mkdir -p "$hidden"
printf 'testonion123.onion\n' > "$hidden/hostname"
sleep 5
`
	if err := os.WriteFile(filepath.Join(dir, "tor"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	proxy, err := startProxy(ctx, "onion", 8000, "")
	if err != nil {
		t.Fatal(err)
	}
	if proxy.mode != "onion" || proxy.url != "http://testonion123.onion" || proxy.done == nil {
		t.Fatalf("unexpected onion proxy: %+v", proxy)
	}
}
