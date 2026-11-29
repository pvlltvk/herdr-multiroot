package scripts

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func fetchCalls(res buildResult) []string {
	var out []string
	for _, line := range res.argvs {
		if strings.Contains(line, "https://") {
			out = append(out, line)
		}
	}
	return out
}

func flagValue(t *testing.T, line, flag string) int {
	t.Helper()
	fields := strings.Fields(line)
	i := slices.Index(fields, flag)
	if i < 0 || i+1 >= len(fields) {
		t.Fatalf("%q lacks %s <n>", line, flag)
	}
	n, err := strconv.Atoi(fields[i+1])
	if err != nil {
		t.Fatalf("%q: %s: %v", line, flag, err)
	}
	return n
}

func TestBuild_CurlIsHardened(t *testing.T) {
	t.Parallel()
	c := buildCase{curl: true, sumTool: "sha256sum", uname: linuxAMD64(), want: outRelease}
	res := runBuild(t, c)
	checkBuild(t, c, res)
	calls := fetchCalls(res)
	if len(calls) != 3 {
		t.Fatalf("curl calls %v, want 3", calls)
	}
	for _, line := range calls {
		if !strings.HasPrefix(line, "-q ") {
			t.Errorf("curl must get -q first, got %q", line)
		}
		for _, want := range []string{"--proto =https", "--proto-redir =https", "--tlsv1.2", "--connect-timeout", "--max-time", "--retry", "--max-filesize"} {
			if !strings.Contains(line, want) {
				t.Errorf("curl call %q lacks %s", line, want)
			}
		}
		limit := flagValue(t, line, "--max-filesize")
		switch {
		case strings.HasSuffix(strings.Fields(line)[len(strings.Fields(line))-1], "/COMMIT"), strings.HasSuffix(line, "/SHA256SUMS"):
			if limit <= 0 || limit > 64*1024 {
				t.Errorf("text file limit %d, want 1..65536: %q", limit, line)
			}
		default:
			if limit <= 0 || limit > 100<<20 {
				t.Errorf("binary limit %d, want 1..104857600: %q", limit, line)
			}
		}
		if flagValue(t, line, "--connect-timeout") <= 0 || flagValue(t, line, "--max-time") <= 0 {
			t.Errorf("curl timeouts must be positive: %q", line)
		}
	}
}

func TestBuild_WgetIsHardened(t *testing.T) {
	t.Parallel()
	c := buildCase{wget: true, sumTool: "sha256sum", uname: linuxAMD64(), want: outRelease}
	res := runBuild(t, c)
	checkBuild(t, c, res)
	calls := fetchCalls(res)
	if len(calls) != 3 {
		t.Fatalf("wget calls %v, want 3", calls)
	}
	for _, line := range calls {
		for _, want := range []string{"--no-config", "--https-only", "--timeout=", "--tries="} {
			if !strings.Contains(line, want) {
				t.Errorf("wget call %q lacks %s", line, want)
			}
		}
	}
}

func TestBuild_BusyBoxWgetFallsBackToSource(t *testing.T) {
	t.Parallel()
	for _, withGo := range []bool{true, false} {
		c := buildCase{wget: true, busybox: true, sumTool: "sha256sum", uname: linuxAMD64(), goBin: withGo}
		name := "without go"
		c.want = outNoGoFail
		if withGo {
			name = "with go"
			c.want = outGoBuild
			c.reasons = []string{"busybox"}
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := runBuild(t, c)
			checkBuild(t, c, res)
			if calls := fetchCalls(res); len(calls) > 0 {
				t.Errorf("BusyBox wget downloaded %v", calls)
			}
			if !containsFold(res.stderr, "busybox") {
				t.Errorf("stderr lacks the BusyBox reason:\n%s", res.stderr)
			}
		})
	}
}

func TestBuild_ReadsOnlyFirstLineOfCommit(t *testing.T) {
	t.Parallel()
	c := buildCase{
		curl: true, sumTool: "sha256sum", uname: linuxAMD64(), want: outRelease,
		tweak: func(r *release) { r.files["COMMIT"] = r.head + "\r\nsecond line\n" },
	}
	checkBuild(t, c, runBuild(t, c))
}

func TestBuild_StagesNextToDestinationAndRenames(t *testing.T) {
	t.Parallel()
	c := buildCase{curl: true, sumTool: "sha256sum", uname: linuxAMD64(), want: outRelease, logMv: true}
	res := runBuild(t, c)
	checkBuild(t, c, res)
	if len(res.mvCalls) != 1 {
		t.Fatalf("mv calls %v, want exactly one", res.mvCalls)
	}
	fields := strings.Fields(res.mvCalls[0])
	if len(fields) != 3 || fields[0] != "-f" || fields[2] != "bin/multiroot" || !strings.HasPrefix(fields[1], "bin/.multiroot.") {
		t.Errorf("mv %q, want -f bin/.multiroot.*/multiroot_linux_amd64 bin/multiroot", res.mvCalls[0])
	}
}

func TestBuild_LeavesNothingButTheBinaryInBin(t *testing.T) {
	t.Parallel()
	asset := "multiroot_linux_amd64"
	tests := []buildCase{
		{name: "installed", curl: true, sumTool: "sha256sum", want: outRelease},
		{
			name: "checksum mismatch", curl: true, sumTool: "sha256sum", want: outRefused,
			tweak: func(r *release) { r.files[asset] += "tampered" },
		},
		{
			name: "falls back to source", curl: true, sumTool: "sha256sum", goBin: true, want: outGoBuild,
			tweak: func(r *release) { r.fail = []string{asset} },
		},
		{
			name: "no go for the fallback", curl: true, sumTool: "sha256sum", want: outNoGoFail,
			tweak: func(r *release) { r.fail = []string{"SHA256SUMS"} },
		},
	}
	for _, c := range tests {
		c.uname = linuxAMD64()
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			res := runBuild(t, c)
			checkBuild(t, c, res)
			if len(res.binLeft) > 0 {
				t.Errorf("bin/ holds %v besides multiroot", res.binLeft)
			}
		})
	}
}

func TestBuild_RefusalRemovesExistingBinary(t *testing.T) {
	t.Parallel()
	asset := "multiroot_linux_amd64"
	for _, stale := range []string{"file", "symlink"} {
		tests := []buildCase{
			{
				name: "checksum mismatch", tweak: func(r *release) { r.files[asset] += "tampered" },
				reasons: []string{asset},
			},
			{
				name: "no checksum line", tweak: func(r *release) { r.files["SHA256SUMS"] = r.sums(map[string]bool{asset: true}) },
			},
			{
				name: "upper-case hex in SHA256SUMS",
				tweak: func(r *release) {
					r.files["SHA256SUMS"] = strings.Replace(r.files["SHA256SUMS"], sha(r.files[asset]), strings.ToUpper(sha(r.files[asset])), 1)
				},
			},
			{name: "no sha256sum or shasum", sumTool: "-", reasons: []string{"sha256sum", "shasum"}},
		}
		for _, c := range tests {
			c.curl, c.goBin, c.stale, c.want, c.uname = true, true, stale, outRefused, linuxAMD64()
			if c.sumTool == "-" {
				c.sumTool = ""
			} else {
				c.sumTool = "sha256sum"
			}
			t.Run(stale+"/"+c.name, func(t *testing.T) {
				t.Parallel()
				checkBuild(t, c, runBuild(t, c))
			})
		}
	}
}

func TestBuild_ReportsHashFailureApartFromMismatch(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, script string }{
		{"the tool fails", "exit 1"},
		{"the tool prints junk", "echo 'not a digest  -'"},
		{"the tool prints a short digest", "echo 'abc123  -'"},
		{"the tool prints an upper-case digest", "echo '" + strings.ToUpper(strings.Repeat("ab", 32)) + "  -'"},
	}
	for _, tt := range tests {
		c := buildCase{curl: true, goBin: true, fakeSum: tt.script, uname: linuxAMD64(), want: outRefused, stale: "file", reasons: []string{"could not hash"}}
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := runBuild(t, c)
			checkBuild(t, c, res)
			if containsAnyFold(res.stderr, "mismatch", "advisories") {
				t.Errorf("a local hashing failure reported as tampering:\n%s", res.stderr)
			}
		})
	}
}

func TestBuild_ReportsMismatchWithSecurityContact(t *testing.T) {
	t.Parallel()
	c := buildCase{
		curl: true, sumTool: "sha256sum", goBin: true, uname: linuxAMD64(), want: outRefused,
		tweak:   func(r *release) { r.files["multiroot_linux_amd64"] += "tampered" },
		reasons: []string{"mismatch", "advisories"},
	}
	checkBuild(t, c, runBuild(t, c))
}

func TestBuild_HashesStdinNotThePath(t *testing.T) {
	t.Parallel()
	c := buildCase{curl: true, sumTool: "sha256sum", uname: linuxAMD64(), want: outRelease, tmpName: `we\ird`}
	checkBuild(t, c, runBuild(t, c))
}

func TestBuild_IgnoresCDPATH(t *testing.T) {
	t.Parallel()
	c := buildCase{curl: true, sumTool: "sha256sum", uname: linuxAMD64(), want: outRelease, cdpath: true}
	res := runBuild(t, c)
	checkBuild(t, c, res)
	if strings.TrimSpace(res.stdout) != "" {
		t.Errorf("stdout %q, want empty (cd printed a CDPATH hit)", res.stdout)
	}
}

func TestBuild_RejectsMalformedManifestVersion(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"0.1.0/../x", "0.1", "v0.1.0", "0.1.0 x", "0.1.0.0", "0..1", "1.2.3-", "a.b.c", "0.1.0;id"} {
		c := buildCase{curl: true, goBin: true, sumTool: "sha256sum", uname: linuxAMD64(), manifest: version}
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			res := runBuild(t, c)
			if res.exit == 0 {
				t.Errorf("exit 0, want a refusal; stderr:\n%s", res.stderr)
			}
			if !containsFold(res.stderr, "version") {
				t.Errorf("stderr does not mention the version:\n%s", res.stderr)
			}
			if len(res.urls) > 0 || len(res.goCalls) > 0 || res.binFound {
				t.Errorf("acted on a malformed version: urls=%v go=%v bin=%v", res.urls, res.goCalls, res.binFound)
			}
		})
	}
}

func TestBuild_AcceptsPrereleaseAndBuildVersions(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"1.2.3-rc.1", "1.2.3+build.5", "1.2.3-rc.1+b"} {
		c := buildCase{curl: true, goBin: true, sumTool: "sha256sum", uname: linuxAMD64(), manifest: version}
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			res := runBuild(t, c)
			if res.exit != 0 {
				t.Fatalf("exit %d; stderr:\n%s", res.exit, res.stderr)
			}
			for _, line := range fetchCalls(res) {
				if !strings.Contains(line, "/releases/download/v"+version+"/") {
					t.Errorf("fetch %q does not use v%s", line, version)
				}
			}
		})
	}
}
