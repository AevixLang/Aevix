package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// defaultRegistryDir is where publish refuses to bypass explicit flags.
func defaultRegistryDir() string {
	if v := os.Getenv("AEVIX_REGISTRY"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".aevix", "registry")
}

var knownRegistrySourcePrefixes = []string{"registry+file+", "registry+https+", "registry+http+"}

func registrySourceKind(source string) (string, string, bool) {
	for _, pre := range knownRegistrySourcePrefixes {
		if strings.HasPrefix(source, pre) {
			return strings.TrimPrefix(source, "registry+"), strings.TrimPrefix(strings.TrimPrefix(source, pre), "+"), true
		}
	}
	return "", "", false
}

func registryReadIndex(dir string) (map[string][]string, error) {
	idxPath := filepath.Join(dir, "index.json")
	b, err := os.ReadFile(idxPath)
	if err != nil {
		return nil, err
	}
	var out struct {
		Name     string   `json:"name"`
		Versions []string `json:"versions"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return map[string][]string{"versions": out.Versions}, nil
}

func registryAddVersion(dir, version string) error {
	idxPath := filepath.Join(dir, "index.json")
	var out struct {
		Name     string   `json:"name"`
		Versions []string `json:"versions"`
	}
	if b, err := os.ReadFile(idxPath); err == nil {
		if err := json.Unmarshal(b, &out); err != nil {
			return fmt.Errorf("parse index: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if out.Name == "" {
		out.Name = filepath.Base(dir)
	}
	// dedupe
	found := false
	for _, v := range out.Versions {
		if v == version {
			found = true
		}
	}
	if !found {
		out.Versions = append(out.Versions, version)
	}
	sort.Strings(out.Versions)
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	// write atomically
	tmp, err := os.CreateTemp(dir, ".aevix-index-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), idxPath)
}

// checksumDir produces sha256:<hex> over a directory's file contents. Used for
// lock pinning verification.
func checksumDir(dir string) (string, error) {
	h := sha256.New()
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("not a regular package file: %s", p)
		}
		rel, _ := filepath.Rel(dir, p)
		h.Write([]byte(rel + ":"))
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		h.Write(data)
		h.Write([]byte("\n"))
		return nil
	})
	if err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// installRegistryPackage keeps the current install until a complete staged
// package matches the lock. Staging beside the destination keeps both renames
// on the same filesystem.
func installRegistryPackage(target, checksum string, stage func(string) error) error {
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".aevix-install-")
	if err != nil {
		return err
	}
	keepBackup := false
	defer func() {
		if !keepBackup {
			_ = os.RemoveAll(tmp)
		}
	}()

	next := filepath.Join(tmp, "next")
	if err := stage(next); err != nil {
		return err
	}
	if checksum != "" {
		if err := checkInstalledChecksum(next, checksum); err != nil {
			return err
		}
	}

	backup := filepath.Join(tmp, "previous")
	hasPrevious := false
	if _, err := os.Lstat(target); err == nil {
		if err := os.Rename(target, backup); err != nil {
			return fmt.Errorf("save current package: %w", err)
		}
		hasPrevious = true
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(next, target); err != nil {
		if hasPrevious {
			if restoreErr := os.Rename(backup, target); restoreErr != nil {
				keepBackup = true
				return fmt.Errorf("replace package: %w; restore failed: %w (previous package retained in %s)", err, restoreErr, backup)
			}
		}
		return fmt.Errorf("replace package: %w", err)
	}
	return nil
}

// packTarball creates a gzip-compressed tarball of src at dst.
func packTarball(src, dst string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	gw := gzip.NewWriter(f)
	defer gw.Close()
	tw := tar.NewWriter(gw)
	defer tw.Close()
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if rel == "." {
			return nil
		}
		if info.IsDir() && info.Name() == ".git" {
			return filepath.SkipDir
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel + "/"
		if !info.IsDir() {
			hdr.Name = rel
			data, rerr := os.ReadFile(p)
			if rerr != nil {
				return rerr
			}
			hdr.Size = int64(len(data))
			hdr.Mode = 0644
			hdr.Typeflag = tar.TypeReg
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if _, err := tw.Write(data); err != nil {
				return err
			}
		} else {
			hdr.Typeflag = tar.TypeDir
			hdr.Mode = 0755
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
		}
		return nil
	})
}

// unpackTarball extracts a gzip tarball at src into dst and validates path
// traversal.
func unpackTarball(src, dst string) error {
	return unpackBoundedTarball(src, dst, registryExpandedLimit)
}

func unpackBoundedTarball(src, dst string, limit int64) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gr.Close()
	expanded := &io.LimitedReader{R: gr, N: limit + 1}
	tr := tar.NewReader(expanded)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for entries := 0; ; entries++ {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if entries == registryEntryLimit {
			return fmt.Errorf("package archive exceeds %d entries", registryEntryLimit)
		}
		if hdr.Size >= expanded.N {
			return fmt.Errorf("expanded package exceeds %d bytes", limit)
		}
		name := filepath.Clean(hdr.Name)
		if name == "" {
			continue
		}
		target := filepath.Join(dst, name)
		if !strings.HasPrefix(target, filepath.Clean(dst)+string(os.PathSeparator)) && target != filepath.Clean(dst) {
			return fmt.Errorf("path traversal in tar entry: %s", hdr.Name)
		}
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("unsupported tar type %d in %s", hdr.Typeflag, hdr.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		_, writeErr := io.Copy(out, tr)
		closeErr := out.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	// Reading to the end checks the gzip trailer, while the same limit
	// also bounds any expanded bytes following the tar end marker.
	if _, err := io.Copy(io.Discard, expanded); err != nil {
		return fmt.Errorf("finish gzip archive: %w", err)
	}
	if expanded.N == 0 {
		return fmt.Errorf("expanded package exceeds %d bytes", limit)
	}
	return nil
}

// cmdServe runs a minimal HTTP directory registry at the given address.
func cmdServe(args []string) error {
	root := defaultRegistryDir()
	addr := ":8080"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--root":
			if i+1 >= len(args) {
				return fmt.Errorf("--root requires a directory")
			}
			root = args[i+1]
			i++
		case "--addr":
			if i+1 >= len(args) {
				return fmt.Errorf("--addr requires a bind address")
			}
			addr = args[i+1]
			i++
		}
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/packages/", func(w http.ResponseWriter, r *http.Request) {
		// routing:
		// GET    /packages/{name}             -> index.json
		// GET    /packages/{name}/versions/{v} -> tarball
		// POST   /packages/{name}/versions/{v}  -> upload tarball + index update
		r.URL.Path = cleanpath(r.URL.Path)
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/packages/"), "/")
		if len(parts) == 1 {
			name := parts[0]
			if r.Method == "GET" {
				http.ServeFile(w, r, filepath.Join(absRoot, name, "index.json"))
				return
			}
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if len(parts) == 3 && parts[1] == "versions" {
			name, ver := parts[0], parts[2]
			verPath := filepath.Join(absRoot, name, "versions", ver)
			tarPath := verPath + ".tar.gz"
			switch r.Method {
			case "GET":
				if _, err := os.Stat(tarPath); err == nil {
					http.ServeFile(w, r, tarPath)
				} else if info, err := os.Stat(verPath); err == nil && info.IsDir() {
					// fall back to a freshly packed tarball
					if err := packTarball(verPath, tarPath); err != nil {
						http.Error(w, err.Error(), http.StatusInternalServerError)
						return
					}
					http.ServeFile(w, r, tarPath)
				} else {
					http.NotFound(w, r)
				}
			case "POST", "PUT":
				tmp, err := os.CreateTemp("", "publish-*.tar.gz")
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				defer tmp.Close()
				if _, err := io.Copy(tmp, r.Body); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				if err := os.MkdirAll(verPath, 0o755); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				// extract
				if err := unpackTarball(tmp.Name(), verPath); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				// store tarball for future
				_ = os.Rename(tmp.Name(), tarPath)
				// append index
				_ = registryAddVersion(filepath.Join(absRoot, name), ver)
				fmt.Fprintf(w, "published %s %s\n", name, ver)
			default:
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			}
			return
		}
		http.NotFound(w, r)
	})
	fmt.Printf("registry serving root=%s at %s\n", absRoot, addr)
	return http.ListenAndServe(addr, mux)
}

func cleanpath(s string) string {
	// shorten query/mailto issues, keep stable
	return strings.TrimSpace(s)
}

func cmdPublish(args []string) error {
	root, err := findProjectRoot()
	if err != nil {
		return err
	}
	m, err := readFrozenManifest(root)
	if err != nil {
		return err
	}
	if !validDepName(m.Name) || m.Name == "std" {
		return fmt.Errorf("invalid package name %q", m.Name)
	}
	if !validRegistryVersion(m.Version) {
		return fmt.Errorf("invalid package version %q", m.Version)
	}
	v, err := parseVersion(m.Version)
	if err != nil || m.Version != v.String() {
		return fmt.Errorf("package version must be canonical, e.g. 1.2.3")
	}
	registry := ""
	switch {
	case len(args) == 0:
		registry = defaultRegistryDir()
	case len(args) == 2 && args[0] == "--registry":
		registry = args[1]
	default:
		return fmt.Errorf("usage: aevix-pm publish [--registry <dir or URL>]")
	}
	if registry == "" {
		return fmt.Errorf("no registry specified")
	}
	tmp, err := os.MkdirTemp("", "aevix-publish-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	content := filepath.Join(tmp, "package")
	if err := stagePublishTree(root, content); err != nil {
		return fmt.Errorf("pack: %w", err)
	}
	if isHTTPUrl(registry) {
		archive := filepath.Join(tmp, "package.tar.gz")
		if err := packTarball(content, archive); err != nil {
			return fmt.Errorf("pack: %w", err)
		}
		file, err := os.Open(archive)
		if err != nil {
			return err
		}
		defer file.Close()
		u := strings.TrimRight(registry, "/") + "/packages/" + m.Name + "/versions/" + m.Version
		resp, err := http.Post(u, "application/gzip", file)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("http %d: %s", resp.StatusCode, string(b))
		}
		fmt.Printf("%s", string(b))
		return nil
	}
	absReg, err := filepath.Abs(registry)
	if err != nil {
		return err
	}
	pkgDir, err := publishToDirectory(absReg, content, m.Name, m.Version)
	if err != nil {
		return fmt.Errorf("publish %s@%s: %w", m.Name, m.Version, err)
	}
	fmt.Printf("published %s@%s -> %s\n", m.Name, m.Version, pkgDir)
	return nil
}

// ----- HTTP registry helpers (0.4.x) -----

func isHTTPUrl(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

const (
	registryIndexLimit    = 1 << 20
	registryDownloadLimit = 32 << 20
	registryExpandedLimit = 256 << 20
	registryEntryLimit    = 30000
	registryTimeout       = 30 * time.Second
)

var registryHTTPClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxResponseHeaderBytes = 1 << 20
	return &http.Client{Transport: transport, Timeout: registryTimeout}
}()

func registryResponse(client *http.Client, url, resource string, limit int64) (*http.Response, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("request registry %s: %w", resource, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("registry %s: %s", resource, resp.Status)
	}
	if resp.ContentLength > limit {
		resp.Body.Close()
		return nil, fmt.Errorf("registry %s exceeds %d bytes", resource, limit)
	}
	return resp, nil
}

func copyRegistryBody(dst io.Writer, src io.Reader, resource string, limit int64) error {
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err != nil {
		return fmt.Errorf("read registry %s: %w", resource, err)
	}
	if n > limit {
		return fmt.Errorf("registry %s exceeds %d bytes", resource, limit)
	}
	return nil
}

func httpRegistryIndex(reg, name string) (map[string]any, error) {
	url := strings.TrimRight(reg, "/") + "/packages/" + name
	resp, err := registryResponse(registryHTTPClient, url, "index", registryIndexLimit)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var data bytes.Buffer
	if err := copyRegistryBody(&data, resp.Body, "index", registryIndexLimit); err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(data.Bytes(), &out); err != nil {
		return nil, fmt.Errorf("decode registry index: %w", err)
	}
	return out, nil
}

func httpFetchTarball(reg, name, version, target string) error {
	url := strings.TrimRight(reg, "/") + "/packages/" + name + "/versions/" + version
	return fetchRegistryTarball(registryHTTPClient, url, target, registryDownloadLimit)
}

func fetchRegistryTarball(client *http.Client, url, target string, limit int64) error {
	resp, err := registryResponse(client, url, "archive", limit)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(parent, ".aevix-download-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	copyErr := copyRegistryBody(f, resp.Body, "archive", limit)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := unpackTarball(f.Name(), target); err != nil {
		return fmt.Errorf("unpack registry archive: %w", err)
	}
	return nil
}

func registryScheme(reg string) string {
	if strings.HasPrefix(reg, "https://") {
		return "https"
	}
	return "http"
}
