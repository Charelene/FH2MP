package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The v1.4.8 release's own manifest (make_manifest.py's bytes, signed with the release key): decoded and written again it is the same bytes,
// so a manifest this tool writes is what Python's json.dumps(indent=1, sort_keys=True) wrote, and the checkout's key verifies it.
func TestPyJSONIsMakeManifestsBytes(t *testing.T) {
	raw, err := os.ReadFile("testdata/release-v1.4.8/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := decodeObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pyJSON(m)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("v1.4.8 written again differs (%v):\n%s", err, got)
	}
	sig, _ := os.ReadFile("testdata/release-v1.4.8/manifest.json.sig")
	s, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	key, err := releaseKey("../../..")
	if err != nil || !ed25519.Verify(key, raw, s) {
		t.Fatalf("release/release-key.pub does not verify v1.4.8's manifest: %v", err)
	}
}

func TestPyJSONEscapesAsPython(t *testing.T) {
	// json.dumps({"b": [], "a": {}, "s": "\"\\\n\t\b\f\x01\x7f\xe9\U0001F600 ~", "n": [1, -2]}, indent=1, sort_keys=True)
	want := "{\n \"a\": {},\n \"b\": [],\n \"n\": [\n  1,\n  -2\n ],\n \"s\": \"\\\"\\\\\\n\\t\\b\\f\\u0001\\u007f\\u00e9\\ud83d\\ude00 ~\"\n}\n"
	got, err := pyJSON(map[string]any{"b": []any{}, "a": map[string]any{}, "s": "\"\\\n\t\b\f\x01\x7fé\U0001F600 ~",
		"n": []any{json.Number("1"), int64(-2)}})
	if err != nil || string(got) != want {
		t.Fatalf("got %q (%v)\nwant %q", got, err, want)
	}
	if _, err := pyJSON(map[string]any{"x": json.Number("1.5")}); err == nil {
		t.Fatal("a fraction was written")
	}
	if _, err := pyJSON(map[string]any{"x": 1.5}); err == nil {
		t.Fatal("a float was written")
	}
}

type tree struct {
	root, dist string
	pub        ed25519.PublicKey
	seed       string
}

func put(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func zipBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		w, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(files[n])
	}
	z.Close()
	return buf.Bytes()
}

func digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// a checkout (its release key) and a release folder holding the shim zip of version ver
func newTree(t *testing.T, ver string, dll []byte) tree {
	t.Helper()
	pub, prv, _ := ed25519.GenerateKey(rand.Reader)
	tr := tree{root: t.TempDir(), dist: t.TempDir(), pub: pub, seed: base64.StdEncoding.EncodeToString(prv.Seed())}
	put(t, filepath.Join(tr.root, "release", "release-key.pub"), []byte(base64.StdEncoding.EncodeToString(pub)+"\n"))
	if dll == nil {
		dll = []byte("MZ...FH2MP-SHIM-VERSION:" + ver + ":END...")
	}
	put(t, filepath.Join(tr.dist, "fh2mp-shim-"+ver+".zip"), zipBytes(t, map[string][]byte{"fh2-mods/FH2MP.dll": dll, "fh2mp/LICENSE.txt": []byte("GPL")}))
	return tr
}

func (tr tree) build(t *testing.T, args ...string) (string, error) {
	t.Helper()
	t.Setenv("FH2MP_RELEASE_KEY", tr.seed)
	t.Setenv("FH2MP_RELEASE_PUBKEY", "")
	return run(append([]string{"manifest-build", "--dist", tr.dist, "--root", tr.root}, args...), nil)
}

func TestManifestBuild(t *testing.T) {
	tr := newTree(t, "1.5.0", nil)
	// a launcher's files in the folder (as a release up to 1.5.4 had them) are not the release's business any more
	put(t, filepath.Join(tr.dist, "EncoreSetup-2.1.0.exe"), []byte("MZ"))
	put(t, filepath.Join(tr.root, "release", "launcher.json"), []byte(`{"version": "2.1.0"}`))
	out, err := tr.build(t, "--tag", "v1.5.0", "--kind", "release")
	if err != nil || out != "manifest for v1.5.0 (release): shim 1.5.0" {
		t.Fatalf("build: %q %v", out, err)
	}
	raw, _ := os.ReadFile(filepath.Join(tr.dist, "manifest.json"))
	sigText, _ := os.ReadFile(filepath.Join(tr.dist, "manifest.json.sig"))
	sig, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigText)))
	if !ed25519.Verify(tr.pub, raw, sig) || !bytes.HasSuffix(sigText, []byte("\n")) {
		t.Fatal("the signature does not verify the manifest's bytes")
	}
	m, err := decodeObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := pyJSON(m)
	if !bytes.Equal(again, raw) || !bytes.HasPrefix(raw, []byte("{\n \"kind\": \"release\",\n \"line\": \"1.5\",\n \"notes\": \"\",\n")) {
		t.Fatalf("not make_manifest.py's layout:\n%s", raw)
	}
	zipRaw, _ := os.ReadFile(filepath.Join(tr.dist, "fh2mp-shim-1.5.0.zip"))
	dll := []byte("MZ...FH2MP-SHIM-VERSION:1.5.0:END...")
	want := map[string]any{"schema": json.Number("1"), "tag": "v1.5.0", "version": "1.5.0", "line": "1.5", "kind": "release",
		"notes": "", "shim": map[string]any{"version": "1.5.0", "name": "fh2mp-shim-1.5.0.zip", "sha256": digest(zipRaw),
			"size": json.Number(fmt.Sprint(len(zipRaw))), "dllSha256": digest(dll)}}
	if a, b := fmt.Sprint(m), fmt.Sprint(want); a != b {
		t.Fatalf("manifest\n got %s\nwant %s", a, b)
	}
	// what ops/release-prod.sh checks after the release is published
	st, _ := os.Stat(filepath.Join(tr.dist, "fh2mp-shim-1.5.0.zip"))
	a, _ := json.Marshal(map[string]any{"assets": []map[string]any{{"name": "fh2mp-shim-1.5.0.zip", "size": st.Size()}}})
	put(t, filepath.Join(tr.dist, "assets.json"), a)
	if out, err := run([]string{"manifest", tr.dist, "v1.5.0", "1.5.0", "--root", tr.root}, nil); err != nil || out != "manifest ok: shim 1.5.0" {
		t.Fatalf("check: %q %v", out, err)
	}

	// a release without a new shim carries it from its own release
	carry := t.TempDir()
	put(t, filepath.Join(carry, "v1.5.0", "manifest.json"), raw)
	put(t, filepath.Join(carry, "v1.5.0", "manifest.json.sig"), sigText)
	out, err = tr.build(t, "--tag", "v1.5.1", "--kind", "hotfix", "--shim-version", "1.5.0", "--carry-dir", carry)
	if err != nil || out != "manifest for v1.5.1 (hotfix): shim 1.5.0 carried" {
		t.Fatalf("carried: %q %v", out, err)
	}
	raw2, _ := os.ReadFile(filepath.Join(tr.dist, "manifest.json"))
	m2, _ := decodeObject(raw2)
	if fmt.Sprint(m2["shim"]) != fmt.Sprint(m["shim"]) || m2["line"] != "1.5" || m2["tag"] != "v1.5.1" || m2["launcher"] != nil {
		t.Fatalf("carried manifest: %s", raw2)
	}
	put(t, filepath.Join(carry, "v1.5.0", "manifest.json"), bytes.Replace(raw, []byte(`"notes": ""`), []byte(`"notes": "x"`), 1))
	if _, err := tr.build(t, "--tag", "v1.5.1", "--kind", "hotfix", "--shim-version", "1.5.0", "--carry-dir", carry); err == nil ||
		!strings.Contains(err.Error(), "is not signed with this key") {
		t.Fatalf("a changed carried manifest: %v", err)
	}
	if _, err := tr.build(t, "--tag", "v1.5.1", "--kind", "hotfix", "--shim-version", "1.4.8", "--carry-dir", carry); err == nil ||
		!strings.Contains(err.Error(), "cannot read the manifest of v1.4.8") {
		t.Fatalf("nothing to carry: %v", err)
	}
}

func TestManifestBuildRefuses(t *testing.T) {
	check := func(what string, tr tree, want string, args ...string) {
		t.Helper()
		if len(args) == 0 {
			args = []string{"--tag", "v1.5.0", "--kind", "release"}
		}
		if _, err := tr.build(t, args...); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v (want %q)", what, err, want)
		}
	}
	check("a debug shim", newTree(t, "1.5.0", []byte("FH2MP-SHIM-VERSION:1.5.0:END FH2MP-SHIM-VERSION:1.5.0-debug:END")), "debug build")
	check("a research shim", newTree(t, "1.5.0", append([]byte("FH2MP-SHIM-VERSION:1.5.0:END"), utf16le("fh2mp-dbg")...)), "debug build")
	check("another version's shim", newTree(t, "1.5.0", []byte("FH2MP-SHIM-VERSION:1.4.8:END")), "this version's marker")
	check("an unknown kind", newTree(t, "1.5.0", nil), "kind \"full\"", "--tag", "v1.5.0", "--kind", "full")
	check("a bad tag", newTree(t, "1.5.0", nil), "tag must look like v1.0.0", "--tag", "1.5.0", "--kind", "release")

	tr := newTree(t, "1.5.0", nil)
	put(t, filepath.Join(tr.dist, "fh2mp-shim-1.5.0.zip"), zipBytes(t, map[string][]byte{"fh2-mods/FH2MP.dll": []byte("FH2MP-SHIM-VERSION:1.5.0:END"),
		"fh2-mods/FH2MPGuide.dll": []byte("MZ")}))
	check("a Guide in the shim zip", tr, "the Guide is Encore's")

	// the launcher is not the release's: a script still passing a launcher minimum is told so, not ignored
	var u usageError
	if _, err := newTree(t, "1.5.0", nil).build(t, "--tag", "v1.5.0", "--kind", "release", "--min-launcher", "2.1.0"); !errors.As(err, &u) {
		t.Fatalf("--min-launcher: %v", err)
	}

	tr = newTree(t, "1.5.0", nil)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	tr.seed = base64.StdEncoding.EncodeToString(other.Seed())
	check("a key that is not the release key", tr, "not the release key's private half")
	tr.seed = ""
	check("no key", tr, "no signing key")
}

func TestKeygenAndZip(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "signing.key")
	out, err := keygen(file)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(file)
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(text)))
	if err != nil || len(seed) != 32 {
		t.Fatalf("seed file: %q %v", text, err)
	}
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	if !strings.HasSuffix(out, "release/release-key.pub: "+base64.StdEncoding.EncodeToString(pub)) {
		t.Fatalf("printed key: %q", out)
	}
	if _, err := keygen(file); err == nil {
		t.Fatal("an existing key was overwritten")
	}

	put(t, filepath.Join(dir, "pkg", "fh2-mods", "FH2MP.dll"), []byte("dll"))
	put(t, filepath.Join(dir, "pkg", "fh2mp", "README.txt"), []byte("readme"))
	zp := filepath.Join(dir, "out.zip")
	if _, err := run([]string{"zip", zp, filepath.Join(dir, "pkg"), "fh2-mods/FH2MP.dll", "fh2mp/README.txt"}, nil); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(zp)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 2 || z.File[0].Name != "fh2-mods/FH2MP.dll" || z.File[1].Name != "fh2mp/README.txt" {
		t.Fatalf("zip members: %v", z.File)
	}
	if _, err := run([]string{"zip", zp, filepath.Join(dir, "pkg"), "../signing.key"}, nil); err == nil {
		t.Fatal("a file outside the folder was packed")
	}
}
