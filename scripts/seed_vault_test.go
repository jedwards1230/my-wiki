// Package scripts holds tests for the repo's shell scripts.
package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// seed runs seed-vault.sh with HOME and the working directory inside a temp
// tree. Targets must stay inside it too, so a broken guard only deletes test files.
func seed(t *testing.T, home, dir, target string) (string, error) {
	t.Helper()
	script, err := filepath.Abs("seed-vault.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script, target)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestSeedVaultRefusesFoldersItDidNotCreate(t *testing.T) {
	tests := []struct {
		name string
		// setup returns the target argument and a path that must survive.
		setup func(t *testing.T, root, home string) (target, keep string)
		want  string
	}{
		{"real vault", func(t *testing.T, root, _ string) (string, string) {
			v := mkdir(t, filepath.Join(root, "vault"))
			write(t, filepath.Join(v, "note.md"), "mine")
			return v, filepath.Join(v, "note.md")
		}, "no .seed-vault marker"},
		{"real vault, trailing slashes", func(t *testing.T, root, _ string) (string, string) {
			v := mkdir(t, filepath.Join(root, "vault"))
			write(t, filepath.Join(v, "note.md"), "mine")
			return v + "//", filepath.Join(v, "note.md")
		}, "no .seed-vault marker"},
		{"relative path", func(t *testing.T, root, _ string) (string, string) {
			v := mkdir(t, filepath.Join(root, "vault"))
			write(t, filepath.Join(v, "note.md"), "mine")
			return "vault", filepath.Join(v, "note.md")
		}, "no .seed-vault marker"},
		{"only hidden files", func(t *testing.T, root, _ string) (string, string) {
			v := mkdir(t, filepath.Join(root, "vault"))
			mkdir(t, filepath.Join(v, ".obsidian"))
			return v, filepath.Join(v, ".obsidian")
		}, "no .seed-vault marker"},
		{"marker is a symlink", func(t *testing.T, root, _ string) (string, string) {
			v := mkdir(t, filepath.Join(root, "vault"))
			write(t, filepath.Join(v, "note.md"), "mine")
			if err := os.Symlink("note.md", filepath.Join(v, ".seed-vault")); err != nil {
				t.Fatal(err)
			}
			return v, filepath.Join(v, "note.md")
		}, "no .seed-vault marker"},
		{"symlink to a seeded folder", func(t *testing.T, root, home string) (string, string) {
			v := filepath.Join(root, "seeded")
			if out, err := seed(t, home, root, v); err != nil {
				t.Fatalf("seeding: %v\n%s", err, out)
			}
			write(t, filepath.Join(v, "added.md"), "added after seeding")
			link := filepath.Join(root, "link")
			if err := os.Symlink(v, link); err != nil {
				t.Fatal(err)
			}
			return link + "/", filepath.Join(v, "added.md")
		}, "symlink"},
		{"empty home folder", func(_ *testing.T, _, home string) (string, string) {
			return home, home
		}, "home folder"},
		{"file", func(t *testing.T, root, _ string) (string, string) {
			f := filepath.Join(root, "file")
			write(t, f, "mine")
			return f, f
		}, "not a folder"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			home := mkdir(t, filepath.Join(root, "home"))
			target, keep := tc.setup(t, root, home)

			out, err := seed(t, home, root, target)
			if err == nil {
				t.Errorf("seed-vault.sh accepted %q:\n%s", target, out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("message %q does not mention %q", out, tc.want)
			}
			if !exists(keep) {
				t.Errorf("%s was deleted", keep)
			}
			if exists(filepath.Join(home, "index.md")) {
				t.Error("the home folder was seeded")
			}
		})
	}
}

func TestSeedVaultReseedsFolderItCreated(t *testing.T) {
	root := t.TempDir()
	home := mkdir(t, filepath.Join(root, "home"))
	vault := filepath.Join(root, "vault")
	if out, err := seed(t, home, root, vault); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	stale := filepath.Join(vault, "stale.md")
	write(t, stale, "left over")
	if out, err := seed(t, home, root, vault); err != nil {
		t.Fatalf("second run: %v\n%s", err, out)
	}
	if exists(stale) {
		t.Error("a reseed kept a stale file")
	}
	if !exists(filepath.Join(vault, "index.md")) {
		t.Error("index.md was not seeded")
	}
}

// The script didn't create this folder, so it may become someone's vault later.
func TestSeedVaultSeedsExistingEmptyFolderOnce(t *testing.T) {
	root := t.TempDir()
	home := mkdir(t, filepath.Join(root, "home"))
	vault := mkdir(t, filepath.Join(root, "vault"))
	if out, err := seed(t, home, root, vault); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	if !exists(filepath.Join(vault, "index.md")) {
		t.Error("index.md was not seeded")
	}
	note := filepath.Join(vault, "note.md")
	write(t, note, "mine")
	if out, err := seed(t, home, root, vault); err == nil {
		t.Errorf("second run was accepted:\n%s", out)
	}
	if !exists(note) {
		t.Error("note.md was deleted")
	}
}
