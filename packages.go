package main

import (
	"archive/zip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const selVersion = "2.3.2"
const cfVersion = "2026.12.2"

type asset struct{ url, sha256 string }

var wheels = map[string]asset{
	"amd64": {"https://files.pythonhosted.org/packages/54/f7/b833046cc18fa9a42d015d8b3e1b9093b576aebb74a8e385715ade49d338/selkies-2.3.2-py3-none-manylinux_2_17_x86_64.whl", "58dbd798a36d83e8ffeb5902ef590e82ec3c1bdba43768294439b0654a3e4182"},
	"arm64": {"https://files.pythonhosted.org/packages/e2/34/e251232172bf28cd63127b2682bf3cd5e38994abf043102e60e61b5992ea/selkies-2.3.2-py3-none-manylinux_2_28_aarch64.whl", "d9efac094bddd48b9f9006419a2a7e0d0f2c64a630cf7fcfede45b6070d9bdb9"},
}
var tunnelHashes = map[string]string{
	"amd64": "758796d8fdea3c095a6899865e50a7a80b99d12d63a6e0e881ac14dcb1da51c2",
	"arm64": "4dcab96c353485a9b7f3919c2762f2875560553469460c821a696b6f16e2d947",
}

func download(a asset, dest string) error {
	client := http.Client{Timeout: 5 * time.Minute}
	res, err := client.Get(a.url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("download %s: %s", a.url, res.Status)
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), io.LimitReader(res.Body, 100<<20))
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != a.sha256 {
		return fmt.Errorf("checksum mismatch for %s", a.url)
	}
	return nil
}

// A Selkies wheel ships native programs and their supporting files. Install
// those two trees in their usual relative layout, without requiring Python.
func unpack(src, dest string) error {
	z, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer z.Close()
	prefix := "selkies-" + selVersion + ".data/"
	for _, entry := range z.File {
		name := entry.Name
		switch {
		case strings.HasPrefix(name, prefix+"scripts/"):
			name = "bin/" + strings.TrimPrefix(name, prefix+"scripts/")
		case strings.HasPrefix(name, prefix+"data/"):
			name = strings.TrimPrefix(name, prefix+"data/")
		case strings.HasPrefix(name, "selkies-"+selVersion+".dist-info/licenses/"):
		default:
			continue
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if !filepath.IsLocal(name) || !entry.Mode().IsRegular() {
			return fmt.Errorf("unexpected package entry %q", name)
		}
		dst := filepath.Join(dest, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		if err := extract(entry, dst); err != nil {
			return err
		}
	}
	return nil
}

func extract(entry *zip.File, dst string) error {
	r, err := entry.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	mode := os.FileMode(0600)
	if entry.Mode()&0111 != 0 || filepath.Base(filepath.Dir(dst)) == "bin" {
		mode = 0700
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	closed := f.Close()
	if err != nil {
		return err
	}
	return closed
}

func setup(root string, local bool) (string, string, error) {
	sel := filepath.Join(root, "selkies-"+selVersion)
	cf := filepath.Join(root, "cloudflared-"+cfVersion)
	bin := filepath.Join(sel, "bin/selkies")
	stage, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(stage)
	if _, err := os.Stat(bin); os.IsNotExist(err) {
		fmt.Fprintln(os.Stderr, "Downloading Selkies...")
		whl := filepath.Join(stage, "selkies.whl")
		if err := download(wheels[runtime.GOARCH], whl); err != nil {
			return "", "", err
		}
		dir := filepath.Join(stage, "selkies")
		if err := unpack(whl, dir); err != nil {
			return "", "", err
		}
		if err := os.Rename(dir, sel); err != nil {
			return "", "", err
		}
	}
	if _, err := os.Stat(cf); !local && os.IsNotExist(err) {
		fmt.Fprintln(os.Stderr, "Downloading cloudflared...")
		a := asset{"https://github.com/cloudflare/cloudflared/releases/download/" + cfVersion + "/cloudflared-linux-" + runtime.GOARCH, tunnelHashes[runtime.GOARCH]}
		tmp := filepath.Join(stage, "cloudflared")
		if err := download(a, tmp); err != nil {
			return "", "", err
		}
		if err := os.Chmod(tmp, 0700); err != nil {
			return "", "", err
		}
		if err := os.Rename(tmp, cf); err != nil {
			return "", "", err
		}
	}
	return bin, cf, nil
}
