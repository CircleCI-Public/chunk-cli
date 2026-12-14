package acceptance

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

// The script's GitHub URLs are fixed, so these tests run the real install.sh
// with a fake curl (and sudo, and sometimes ln) first on PATH.

const fakeCurl = `#!/bin/sh
# Handles the calls install.sh makes: -o <file> <url> for the archive and for
# checksums.txt, by copying the fixtures the test wrote.
out=""
url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift ;;
    -*) ;;
    *) url="$1" ;;
  esac
  shift
done
case "$url" in
  *.tar.gz) cp "$FIXTURES/archive.tar.gz" "$out" ;;
  */checksums.txt) cp "$FIXTURES/checksums.txt" "$out" ;;
  *) echo "fake curl: unexpected url $url" >&2; exit 1 ;;
esac
`

const fakeSudoFails = `#!/bin/sh
echo sudo-called > "$FAKES/sudo-called"
exit 1
`

const fakeSudoRecords = `#!/bin/sh
echo "$*" >> "$FAKES/sudo-calls"
exit 0
`

// fakeLnFailsForFactory fails only the call that creates the factory link.
const fakeLnFailsForFactory = `#!/bin/sh
for last; do :; done
case "$last" in
  */factory) echo "ln: simulated failure" >&2; exit 1 ;;
esac
exec /bin/ln "$@"
`

type installRun struct {
	stderr   string
	exitCode int
	fakes    string
}

// installScript runs install.sh into destDir with the fakes on PATH. extra maps
// a fake's name to its script, in addition to curl.
func installScript(t *testing.T, destDir string, extra map[string]string) installRun {
	t.Helper()

	fakes := t.TempDir()
	fixtures := t.TempDir()
	write := func(dir, name, content string, mode os.FileMode) {
		t.Helper()
		err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode)
		assert.NilError(t, err)
	}
	write(fakes, "curl", fakeCurl, 0o755)
	for name, script := range extra {
		write(fakes, name, script, 0o755)
	}

	osName := map[string]string{"linux": "Linux", "darwin": "Darwin"}[runtime.GOOS]
	arch := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[runtime.GOARCH]
	if osName == "" || arch == "" {
		t.Skipf("install.sh does not support %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	archiveName := fmt.Sprintf("chunk-cli_%s_%s.tar.gz", osName, arch)

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte("#!/bin/sh\necho fake chunk\n")
	err := tw.WriteHeader(&tar.Header{Name: "chunk", Mode: 0o755, Size: int64(len(body))})
	assert.NilError(t, err)
	_, err = tw.Write(body)
	assert.NilError(t, err)
	err = tw.Close()
	assert.NilError(t, err)
	err = gz.Close()
	assert.NilError(t, err)
	write(fixtures, "archive.tar.gz", buf.String(), 0o644)
	sum := sha256.Sum256(buf.Bytes())
	write(fixtures, "checksums.txt", fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), archiveName), 0o644)

	script, err := filepath.Abs(filepath.Join("..", "install.sh"))
	assert.NilError(t, err)
	cmd := exec.Command("bash", script)
	cmd.Env = []string{
		"HOME=" + t.TempDir(),
		"PATH=" + fakes + string(os.PathListSeparator) + os.Getenv("PATH"),
		"DESTDIR=" + destDir,
		"VERSION=1.2.3",
		"NO_COLOR=1",
		"FIXTURES=" + fixtures,
		"FAKES=" + fakes,
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	exitCode := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("run install.sh: %v", err)
		}
		exitCode = exitErr.ExitCode()
	}
	return installRun{stderr: stderr.String(), exitCode: exitCode, fakes: fakes}
}

func assertChunkInstalled(t *testing.T, destDir string) {
	t.Helper()
	info, err := os.Stat(filepath.Join(destDir, "chunk"))
	assert.NilError(t, err)
	assert.Check(t, info.Mode().Perm()&0o111 != 0, "chunk is not executable")
}

func TestInstallScriptLinksFactory(t *testing.T) {
	dest := t.TempDir()

	res := installScript(t, dest, map[string]string{"sudo": fakeSudoFails})

	assert.Check(t, cmp.Equal(res.exitCode, 0), "stderr: %s", res.stderr)
	assertChunkInstalled(t, dest)
	target, err := os.Readlink(filepath.Join(dest, "factory"))
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(target, "chunk"), "the link is relative")
	assert.Check(t, cmp.Contains(res.stderr, "Installed:"), "stderr: %s", res.stderr)
	// A successful link is silent.
	assert.Check(t, !strings.Contains(res.stderr, "factory"), "stderr: %s", res.stderr)
	assert.Check(t, !strings.Contains(res.stderr, "Linked"), "stderr: %s", res.stderr)
	_, err = os.Stat(filepath.Join(res.fakes, "sudo-called"))
	assert.Check(t, os.IsNotExist(err), "sudo was used for a writable directory")
}

func TestInstallScriptReplacesExistingChunkLink(t *testing.T) {
	for name, target := range map[string]string{
		"relative": "chunk",
		"absolute": "", // set below: DESTDIR/chunk
	} {
		t.Run(name, func(t *testing.T) {
			dest := t.TempDir()
			if target == "" {
				target = filepath.Join(dest, "chunk")
			}
			link := filepath.Join(dest, "factory")
			err := os.Symlink(target, link)
			assert.NilError(t, err)

			for range 2 { // and again: idempotent
				res := installScript(t, dest, nil)
				assert.Check(t, cmp.Equal(res.exitCode, 0), "stderr: %s", res.stderr)
				got, err := os.Readlink(link)
				assert.NilError(t, err)
				assert.Check(t, cmp.Equal(got, "chunk"))
				assert.Check(t, !strings.Contains(res.stderr, "already exists"), "stderr: %s", res.stderr)
				assert.Check(t, !strings.Contains(res.stderr, "factory"), "stderr: %s", res.stderr)
			}
		})
	}
}

func TestInstallScriptLeavesOtherFactoryAlone(t *testing.T) {
	cases := map[string]func(t *testing.T, link string){
		"a regular file": func(t *testing.T, link string) {
			err := os.WriteFile(link, []byte("mine"), 0o755)
			assert.NilError(t, err)
		},
		"a link to another program": func(t *testing.T, link string) {
			err := os.Symlink("/bin/echo", link)
			assert.NilError(t, err)
		},
		"a broken link": func(t *testing.T, link string) {
			err := os.Symlink(filepath.Join(filepath.Dir(link), "no-such-target"), link)
			assert.NilError(t, err)
		},
		"a directory": func(t *testing.T, link string) {
			err := os.Mkdir(link, 0o755)
			assert.NilError(t, err)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			dest := t.TempDir()
			link := filepath.Join(dest, "factory")
			setup(t, link)
			before, err := os.Lstat(link)
			assert.NilError(t, err)
			var beforeTarget string
			if before.Mode()&os.ModeSymlink != 0 {
				beforeTarget, err = os.Readlink(link)
				assert.NilError(t, err)
			}

			res := installScript(t, dest, nil)

			assert.Check(t, cmp.Equal(res.exitCode, 0), "stderr: %s", res.stderr)
			assertChunkInstalled(t, dest)
			assert.Check(t, cmp.Contains(res.stderr, link+" already exists; left as it is"), "stderr: %s", res.stderr)
			// The note says only that the file exists: it names neither a link nor chunk.
			for _, line := range strings.Split(res.stderr, "\n") {
				if strings.Contains(line, "already exists") {
					assert.Check(t, strings.HasSuffix(line, " "+link+" already exists; left as it is"), "line: %s", line)
					// (the path itself may hold either word, so look at the rest.)
					rest := strings.ToLower(strings.ReplaceAll(line, link, ""))
					assert.Check(t, !strings.Contains(rest, "chunk") && !strings.Contains(rest, "link"), "line: %s", line)
				}
			}
			assert.Check(t, cmp.Contains(res.stderr, "Installed:"), "stderr: %s", res.stderr)

			after, err := os.Lstat(link)
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(after.Mode(), before.Mode()))
			switch {
			case before.Mode()&os.ModeSymlink != 0:
				got, err := os.Readlink(link)
				assert.NilError(t, err)
				assert.Check(t, cmp.Equal(got, beforeTarget))
			case before.Mode().IsRegular():
				got, err := os.ReadFile(link)
				assert.NilError(t, err)
				assert.Check(t, cmp.Equal(string(got), "mine"))
			}
		})
	}
}

func TestInstallScriptLinkFailureIsAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dest := t.TempDir()

	res := installScript(t, dest, map[string]string{"ln": fakeLnFailsForFactory})

	assert.Check(t, res.exitCode != 0, "stderr: %s", res.stderr)
	assert.Check(t, cmp.Contains(res.stderr, filepath.Join(dest, "factory")), "stderr: %s", res.stderr)
	assert.Check(t, !strings.Contains(res.stderr, "Installed:"), "stderr: %s", res.stderr)
	assertChunkInstalled(t, dest)
}

func TestInstallScriptUsesSudoForLinkWhenNeeded(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dest := t.TempDir()
	err := os.Chmod(dest, 0o555)
	assert.NilError(t, err)
	t.Cleanup(func() { _ = os.Chmod(dest, 0o755) })

	res := installScript(t, dest, map[string]string{"sudo": fakeSudoRecords})

	assert.Check(t, cmp.Equal(res.exitCode, 0), "stderr: %s", res.stderr)
	calls, err := os.ReadFile(filepath.Join(res.fakes, "sudo-calls"))
	assert.NilError(t, err)
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	var installed, linked bool
	for _, line := range lines {
		if strings.HasPrefix(line, "install ") && strings.HasSuffix(line, " "+filepath.Join(dest, "chunk")) {
			installed = true
		}
		if line == "ln -sfn chunk "+filepath.Join(dest, "factory") {
			linked = true
		}
	}
	assert.Check(t, installed, "sudo calls: %v", lines)
	assert.Check(t, linked, "sudo calls: %v", lines)
}

func TestInstallScriptIsValidBash(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "install.sh"))
	assert.NilError(t, err)
	out, err := exec.Command("bash", "-n", script).CombinedOutput()
	assert.NilError(t, err, "%s", out)
}
