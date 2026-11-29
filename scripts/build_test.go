package scripts

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	releasePrefix = "https://github.com/pvlltvk/herdr-multiroot/releases/download/v0.1.0/"
	goMarker      = "built by fake go\n"
)

var (
	requiredTools = []string{"sh", "git", "dirname", "sed", "mkdir", "mktemp", "mv", "chmod", "rm", "cat", "tr"}
	optionalTools = []string{"head", "cut", "grep", "awk", "cmp", "basename", "cp", "tail", "wc"}
	allAssets     = []string{"multiroot_linux_amd64", "multiroot_linux_arm64", "multiroot_darwin_amd64", "multiroot_darwin_arm64"}
)

const pluginManifest = `id = "multiroot"
name = "multiroot"
version = "0.1.0"
min_herdr_version = "0.9.1"
platforms = ["linux", "macos"]

[[build]]
command = ["sh", "scripts/build.sh"]
`

type release struct {
	head  string
	files map[string]string
	fail  []string
}

func newRelease(head string) *release {
	r := &release{head: head, files: map[string]string{"COMMIT": head + "\n"}}
	for _, name := range allAssets {
		r.files[name] = "release bytes of " + name + "\x00\x01\n"
	}
	r.files["SHA256SUMS"] = r.sums(nil)
	return r
}

func sha(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func (r *release) sums(skip map[string]bool) string {
	var b strings.Builder
	for _, name := range allAssets {
		if skip[name] {
			continue
		}
		fmt.Fprintf(&b, "%s  %s\n", sha(r.files[name]), name)
	}
	return b.String()
}

type outcome int

const (
	outRelease outcome = iota
	outGoBuild
	outRefused
	outNoGoFail
)

type buildCase struct {
	name    string
	curl    bool
	wget    bool
	sumTool string
	goBin   bool
	uname   [2]string
	asset   string
	tweak   func(r *release)
	want    outcome
	reasons []string

	busybox  bool
	fakeSum  string
	logMv    bool
	cdpath   bool
	manifest string
	tmpName  string
	stale    string
}

type buildResult struct {
	runResult
	urls     []string
	goCalls  []string
	binBytes string
	binMode  os.FileMode
	binFound bool
	tmpLeft  []string
	argvs    []string
	mvCalls  []string
	binLeft  []string
	binLstat bool
}

const fakeFetch = `#!/bin/sh
echo "$*" >> '%[7]s'
out=
url=
while [ $# -gt 0 ]; do
	case $1 in
	%[1]s) out=$2; shift 2; continue ;;
	https://*) url=$1 ;;
	esac
	shift
done
echo "$url" >> '%[2]s'
case $url in
'%[3]s'*) name=${url#'%[3]s'} ;;
*) exit %[4]d ;;
esac
case " %[5]s " in
*" $name "*) exit %[4]d ;;
esac
case $name in
*/*) exit %[4]d ;;
esac
[ -f '%[6]s'/"$name" ] || exit %[4]d
if [ -z "$out" ] || [ "$out" = - ]; then
	cat '%[6]s'/"$name"
else
	cat '%[6]s'/"$name" > "$out"
fi
`

const fakeUname = `#!/bin/sh
out=
for a in "$@"; do
	case $a in
	-s) out="$out${out:+ }%[1]s" ;;
	-m) out="$out${out:+ }%[2]s" ;;
	-sm|-ms) out="$out${out:+ }%[1]s %[2]s" ;;
	esac
done
[ -n "$out" ] || out='%[1]s'
echo "$out"
`

const fakeGo = `#!/bin/sh
echo "$*" >> '%[1]s'
prev=
for a in "$@"; do
	if [ "$prev" = -o ]; then
		mkdir -p "$(dirname "$a")"
		printf '%%s' '%[2]s' > "$a"
	fi
	prev=$a
done
`

func linkTool(t *testing.T, binDir, name string) bool {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		return false
	}
	if err := os.Symlink(path, filepath.Join(binDir, name)); err != nil {
		t.Fatal(err)
	}
	return true
}

func writeScript(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func runBuild(t *testing.T, c buildCase) buildResult {
	t.Helper()
	if c.sumTool != "" {
		if _, err := exec.LookPath(c.sumTool); err != nil {
			t.Skipf("%s is not installed", c.sumTool)
		}
	}
	scriptSrc, err := os.ReadFile("build.sh")
	if err != nil {
		t.Fatal(err)
	}

	work := t.TempDir()
	manifest := pluginManifest
	if c.manifest != "" {
		manifest = strings.Replace(manifest, `"0.1.0"`, `"`+c.manifest+`"`, 1)
	}
	writeFile(t, filepath.Join(work, "herdr-plugin.toml"), manifest)
	if err := os.MkdirAll(filepath.Join(work, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeScript(t, filepath.Join(work, "scripts", "build.sh"), string(scriptSrc))
	hostGit(t, work, "init", "-q")
	hostGit(t, work, "add", ".")
	hostGit(t, work, "commit", "-q", "-m", "init")
	head := hostGit(t, work, "rev-parse", "HEAD")

	switch c.stale {
	case "file":
		writeFile(t, filepath.Join(work, "bin", "multiroot"), "stale\n")
	case "symlink":
		if err := os.MkdirAll(filepath.Join(work, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(work, "nowhere"), filepath.Join(work, "bin", "multiroot")); err != nil {
			t.Fatal(err)
		}
	}

	rel := newRelease(head)
	if c.tweak != nil {
		c.tweak(rel)
	}
	fixtures := t.TempDir()
	for name, content := range rel.files {
		writeFile(t, filepath.Join(fixtures, name), content)
	}

	aux := t.TempDir()
	urlLog := filepath.Join(aux, "urls.log")
	goLog := filepath.Join(aux, "go.log")
	argvLog := filepath.Join(aux, "argv.log")
	mvLog := filepath.Join(aux, "mv.log")
	binDir := filepath.Join(aux, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range requiredTools {
		if c.logMv && name == "mv" {
			realMv, err := exec.LookPath("mv")
			if err != nil {
				t.Fatal(err)
			}
			writeScript(t, filepath.Join(binDir, "mv"), fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%s'\nexec '%s' \"$@\"\n", mvLog, realMv))
			continue
		}
		if !linkTool(t, binDir, name) {
			t.Fatalf("required tool %s not found on the host", name)
		}
	}
	for _, name := range optionalTools {
		linkTool(t, binDir, name)
	}
	if c.sumTool != "" {
		linkTool(t, binDir, c.sumTool)
	}
	if c.fakeSum != "" {
		writeScript(t, filepath.Join(binDir, "sha256sum"), "#!/bin/sh\n"+c.fakeSum+"\n")
	}
	fail := strings.Join(rel.fail, " ")
	if c.curl {
		writeScript(t, filepath.Join(binDir, "curl"), fmt.Sprintf(fakeFetch, "-o|--output", urlLog, releasePrefix, 22, fail, fixtures, argvLog))
	}
	if c.wget {
		script := fmt.Sprintf(fakeFetch, "-O|--output-document", urlLog, releasePrefix, 8, fail, fixtures, argvLog)
		if c.busybox {
			script = strings.Replace(script, "\n", "\ncase \"$1\" in --help) echo 'BusyBox v1.36.1 multi-call binary.'; exit 0 ;; esac\n", 1)
		}
		writeScript(t, filepath.Join(binDir, "wget"), script)
	}
	writeScript(t, filepath.Join(binDir, "uname"), fmt.Sprintf(fakeUname, c.uname[0], c.uname[1]))
	if c.goBin {
		writeScript(t, filepath.Join(binDir, "go"), fmt.Sprintf(fakeGo, goLog, goMarker))
	}

	env := isolatedEnv(t, binDir)
	if c.cdpath {
		decoy := t.TempDir()
		writeFile(t, filepath.Join(decoy, "herdr-plugin.toml"), strings.Replace(pluginManifest, `"0.1.0"`, `"9.9.9"`, 1))
		if err := os.MkdirAll(filepath.Join(decoy, "scripts"), 0o755); err != nil {
			t.Fatal(err)
		}
		env = append(env, "CDPATH="+decoy)
	}
	if c.tmpName != "" {
		odd := filepath.Join(t.TempDir(), c.tmpName)
		if err := os.MkdirAll(odd, 0o755); err != nil {
			t.Fatal(err)
		}
		env = slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "TMPDIR=") })
		env = append(env, "TMPDIR="+odd)
	}
	tmp := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "TMPDIR="); ok {
			tmp = v
		}
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	res := buildResult{runResult: run(t, work, env, sh, "scripts/build.sh")}

	res.urls = nonEmptyLines(readFileOrEmpty(t, urlLog))
	res.goCalls = nonEmptyLines(readFileOrEmpty(t, goLog))
	res.argvs = nonEmptyLines(readFileOrEmpty(t, argvLog))
	res.mvCalls = nonEmptyLines(readFileOrEmpty(t, mvLog))
	if _, err := os.Lstat(filepath.Join(work, "bin", "multiroot")); err == nil {
		res.binLstat = true
	}
	if binEntries, err := os.ReadDir(filepath.Join(work, "bin")); err == nil {
		for _, e := range binEntries {
			if e.Name() != "multiroot" {
				res.binLeft = append(res.binLeft, e.Name())
			}
		}
	}
	info, err := os.Stat(filepath.Join(work, "bin", "multiroot"))
	if err == nil {
		res.binFound = true
		res.binMode = info.Mode().Perm()
		res.binBytes = readFileOrEmpty(t, filepath.Join(work, "bin", "multiroot"))
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		res.tmpLeft = append(res.tmpLeft, e.Name())
	}
	return res
}

func nonEmptyLines(s string) []string {
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func checkBuild(t *testing.T, c buildCase, res buildResult) {
	t.Helper()
	for _, u := range res.urls {
		if !strings.HasPrefix(u, releasePrefix) {
			t.Errorf("requested URL %q does not start with %q", u, releasePrefix)
		}
	}
	if len(res.tmpLeft) > 0 {
		t.Errorf("script left %v in TMPDIR", res.tmpLeft)
	}
	if len(res.binLeft) > 0 {
		t.Errorf("script left %v in bin/", res.binLeft)
	}
	asset := c.asset
	if asset == "" {
		asset = "multiroot_linux_amd64"
	}
	switch c.want {
	case outRelease:
		if res.exit != 0 {
			t.Fatalf("exit %d, want 0; stderr:\n%s", res.exit, res.stderr)
		}
		want := newRelease("").files[asset]
		if !res.binFound || res.binBytes != want {
			t.Errorf("bin/multiroot found=%v bytes=%q, want the release asset %q", res.binFound, res.binBytes, want)
		}
		if res.binMode != 0o755 {
			t.Errorf("bin/multiroot mode %v, want 0755", res.binMode)
		}
		if len(res.goCalls) > 0 {
			t.Errorf("go was called: %v", res.goCalls)
		}
	case outRefused:
		if res.exit == 0 {
			t.Errorf("exit 0, want a refusal")
		}
		if res.binFound || res.binLstat {
			t.Errorf("bin/multiroot exists after a refusal")
		}
		if len(res.goCalls) > 0 {
			t.Errorf("go was called after a refusal: %v", res.goCalls)
		}
		if strings.TrimSpace(res.stderr) == "" {
			t.Errorf("stderr is empty")
		}
	case outGoBuild:
		if res.exit != 0 {
			t.Fatalf("exit %d, want 0; stderr:\n%s", res.exit, res.stderr)
		}
		if len(res.goCalls) != 1 {
			t.Fatalf("go calls %v, want exactly one", res.goCalls)
		}
		args := strings.Fields(res.goCalls[0])
		if len(args) == 0 || args[0] != "build" || !slices.Contains(args, "-o") || !slices.Contains(args, "./cmd/multiroot") {
			t.Errorf("go called with %q, want build -o bin/multiroot ./cmd/multiroot", res.goCalls[0])
		}
		if !res.binFound || res.binBytes != goMarker {
			t.Errorf("bin/multiroot found=%v bytes=%q, want the go build output", res.binFound, res.binBytes)
		}
		if strings.TrimSpace(res.stderr) == "" {
			t.Errorf("stderr is empty, want the reason for building from source")
		}
	case outNoGoFail:
		if res.exit == 0 {
			t.Errorf("exit 0, want failure without go")
		}
		if res.binFound {
			t.Errorf("bin/multiroot exists")
		}
		if !strings.Contains(res.stderr, "--ref v0.1.0") {
			t.Errorf("stderr lacks %q:\n%s", "--ref v0.1.0", res.stderr)
		}
	}
	if len(c.reasons) > 0 && !containsAnyFold(res.stderr, c.reasons...) {
		t.Errorf("stderr mentions none of %q:\n%s", c.reasons, res.stderr)
	}
}

func linuxAMD64() [2]string { return [2]string{"Linux", "x86_64"} }

func TestBuild_UsesVerifiedRelease(t *testing.T) {
	t.Parallel()
	tests := []buildCase{
		{name: "curl only, sha256sum", curl: true, sumTool: "sha256sum"},
		{name: "wget only, sha256sum", wget: true, sumTool: "sha256sum"},
		{name: "curl and wget", curl: true, wget: true, sumTool: "sha256sum"},
		{name: "curl only, shasum", curl: true, sumTool: "shasum"},
		{name: "wget only, shasum", wget: true, sumTool: "shasum"},
		{
			name: "COMMIT without a trailing newline", curl: true, sumTool: "sha256sum",
			tweak: func(r *release) { r.files["COMMIT"] = r.head },
		},
		{
			name: "go present but unused", curl: true, sumTool: "sha256sum", goBin: true,
		},
	}
	for _, c := range tests {
		c.want = outRelease
		c.uname = linuxAMD64()
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			checkBuild(t, c, runBuild(t, c))
		})
	}
}

func TestBuild_RequestsAssetForPlatform(t *testing.T) {
	t.Parallel()
	tests := []struct {
		s, m, asset string
	}{
		{"Linux", "x86_64", "multiroot_linux_amd64"},
		{"Linux", "aarch64", "multiroot_linux_arm64"},
		{"Darwin", "arm64", "multiroot_darwin_arm64"},
		{"Darwin", "x86_64", "multiroot_darwin_amd64"},
	}
	for _, tt := range tests {
		t.Run(tt.s+"_"+tt.m, func(t *testing.T) {
			t.Parallel()
			c := buildCase{curl: true, sumTool: "sha256sum", uname: [2]string{tt.s, tt.m}, asset: tt.asset, want: outRelease}
			res := runBuild(t, c)
			checkBuild(t, c, res)
			for _, u := range res.urls {
				name := strings.TrimPrefix(u, releasePrefix)
				if strings.HasPrefix(name, "multiroot_") && name != tt.asset {
					t.Errorf("requested %s, want only %s", name, tt.asset)
				}
			}
			if !slices.Contains(res.urls, releasePrefix+tt.asset) {
				t.Errorf("URLs %v lack %s", res.urls, tt.asset)
			}
		})
	}
}

func TestBuild_RefusesUnverifiableRelease(t *testing.T) {
	t.Parallel()
	asset := "multiroot_linux_amd64"
	tests := []buildCase{
		{
			name: "hash in SHA256SUMS is wrong", curl: true, sumTool: "sha256sum", goBin: true,
			tweak: func(r *release) {
				r.files["SHA256SUMS"] = strings.Replace(r.files["SHA256SUMS"], sha(r.files[asset]), sha("tampered"), 1)
			},
			reasons: []string{asset},
		},
		{
			name: "hash in SHA256SUMS is wrong, checked with shasum", curl: true, sumTool: "shasum", goBin: true,
			tweak: func(r *release) {
				r.files["SHA256SUMS"] = strings.Replace(r.files["SHA256SUMS"], sha(r.files[asset]), sha("tampered"), 1)
			},
			reasons: []string{asset},
		},
		{
			name: "downloaded bytes differ from the listed hash", wget: true, sumTool: "sha256sum", goBin: true,
			tweak: func(r *release) {
				r.files[asset] += "tampered"
			},
			reasons: []string{asset},
		},
		{
			name: "SHA256SUMS has no line for the asset", curl: true, sumTool: "sha256sum", goBin: true,
			tweak: func(r *release) {
				r.files["SHA256SUMS"] = r.sums(map[string]bool{asset: true})
			},
		},
		{
			name: "no sha256sum or shasum", curl: true, goBin: true,
			reasons: []string{"sha256sum", "shasum", "checksum"},
		},
	}
	for _, c := range tests {
		c.want = outRefused
		c.uname = linuxAMD64()
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			checkBuild(t, c, runBuild(t, c))
		})
	}
}

func TestBuild_FallsBackToGo(t *testing.T) {
	t.Parallel()
	other := strings.Repeat("a", 40)
	tests := []buildCase{
		{
			name: "COMMIT differs", curl: true, sumTool: "sha256sum",
			tweak:   func(r *release) { r.files["COMMIT"] = other + "\n" },
			reasons: []string{"commit"},
		},
		{
			name: "COMMIT download fails", curl: true, sumTool: "sha256sum",
			tweak:   func(r *release) { r.fail = []string{"COMMIT"} },
			reasons: []string{"commit"},
		},
		{
			name: "COMMIT is missing from the release", wget: true, sumTool: "sha256sum",
			tweak:   func(r *release) { delete(r.files, "COMMIT") },
			reasons: []string{"commit"},
		},
		{
			name: "binary download fails", curl: true, sumTool: "sha256sum",
			tweak:   func(r *release) { r.fail = []string{"multiroot_linux_amd64"} },
			reasons: []string{"multiroot_linux_amd64", "download"},
		},
		{
			name: "SHA256SUMS download fails", wget: true, sumTool: "sha256sum",
			tweak:   func(r *release) { r.fail = []string{"SHA256SUMS"} },
			reasons: []string{"sha256sums", "download"},
		},
		{
			name: "neither curl nor wget", sumTool: "sha256sum",
			reasons: []string{"curl", "wget"},
		},
		{
			name: "unsupported platform FreeBSD/amd64", curl: true, sumTool: "sha256sum",
			uname:   [2]string{"FreeBSD", "amd64"},
			reasons: []string{"freebsd", "platform", "unsupported"},
		},
		{
			name: "unsupported platform Linux/riscv64", curl: true, sumTool: "sha256sum",
			uname:   [2]string{"Linux", "riscv64"},
			reasons: []string{"riscv64", "platform", "unsupported"},
		},
	}
	for _, c := range tests {
		if c.uname == ([2]string{}) {
			c.uname = linuxAMD64()
		}
		t.Run(c.name+" with go", func(t *testing.T) {
			t.Parallel()
			c := c
			c.goBin = true
			c.want = outGoBuild
			checkBuild(t, c, runBuild(t, c))
		})
		t.Run(c.name+" without go", func(t *testing.T) {
			t.Parallel()
			c := c
			c.want = outNoGoFail
			c.reasons = nil
			checkBuild(t, c, runBuild(t, c))
		})
	}
}

func TestBuild_UnsupportedPlatformRequestsNothing(t *testing.T) {
	t.Parallel()
	c := buildCase{curl: true, sumTool: "sha256sum", goBin: true, uname: [2]string{"FreeBSD", "amd64"}, want: outGoBuild}
	res := runBuild(t, c)
	checkBuild(t, c, res)
	for _, u := range res.urls {
		if strings.Contains(u, "multiroot_") {
			t.Errorf("requested a binary on an unsupported platform: %s", u)
		}
	}
}
