//go:build linux

// Tests for Git's credentials and author in the guest.
//
// These tests need no VM, and run the real Git when it is installed. They check that Git gets the
// services' placeholders from the credentials file, and that it only reads the file, never
// changes it; and that Git commits with the author the host sends.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/protocol"
)

// gitCredential runs `git credential <action>` for gitlab.com or host with
// the system configuration system, and returns its output and error.
func gitCredential(t *testing.T, git, system, action, input string) (string, error) {
	t.Helper()
	cmd := exec.Command(git, "credential", action)
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_SYSTEM=" + system,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	return string(out), err
}

func TestGitGetsThePlaceholderAndNeverChangesTheFile(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("needs git")
	}
	// As in the VM, the folder exists already, private, as the parent of the
	// SSH host key's folder.
	dir := filepath.Join(t.TempDir(), "caspian")
	if err := os.MkdirAll(filepath.Join(dir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	system := filepath.Join(t.TempDir(), "gitconfig")
	own := "[core]\n\teditor = vim\n"
	if err := os.WriteFile(system, []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	line := "https://oauth2:glpat-caspianplaceholder00000@gitlab.com"
	for range 2 { // every boot writes it again
		if err := writeGitConfig(dir, system, []string{line}, protocol.GitUser{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]os.FileMode{dir: 0o755, filepath.Join(dir, "ssh"): 0o700,
		filepath.Join(dir, "git-credentials"): 0o644, filepath.Join(dir, "gitconfig"): 0o644} {
		if info, err := os.Stat(path); err != nil {
			t.Error(err)
		} else if info.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %v", path, info.Mode().Perm(), want)
		}
	}
	data, _ := os.ReadFile(system)
	if !strings.HasPrefix(string(data), own) || strings.Count(string(data), "[include]") != 1 {
		t.Errorf("the system configuration keeps the image's settings and includes Caspian's once:\n%s", data)
	}

	out, err := gitCredential(t, git, system, "fill", "protocol=https\nhost=gitlab.com\npath=group/repo.git\n\n")
	if err != nil || !strings.Contains(out, "username=oauth2\n") ||
		!strings.Contains(out, "password=glpat-caspianplaceholder00000\n") {
		t.Errorf("Git gets the placeholder: %q %v", out, err)
	}
	// After a success or a rejection, Git asks its helpers to store or
	// erase the credential: the file stays as Caspian wrote it.
	used := "protocol=https\nhost=gitlab.com\nusername=oauth2\npassword=glpat-caspianplaceholder00000\n\n"
	for _, action := range []string{"approve", "reject"} {
		if _, err := gitCredential(t, git, system, action, used); err != nil {
			t.Errorf("git credential %s: %v", action, err)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "git-credentials")); string(data) != line+"\n" {
		t.Errorf("the credentials file changed: %q", data)
	}
	// Another host gets nothing from Caspian.
	if out, err := gitCredential(t, git, system, "fill", "protocol=https\nhost=example.com\n\n"); err == nil ||
		strings.Contains(out, "placeholder") {
		t.Errorf("another host gets no placeholder: %q %v", out, err)
	}
}

// gitAuthor returns the author that Git would commit with in repo, as
// "name <email>", under the system configuration system and the VM's own
// configuration global ("/dev/null" for none), or Git's error.
func gitAuthor(t *testing.T, git, system, global, repo string) (string, error) {
	t.Helper()
	cmd := exec.Command(git, "-C", repo, "var", "GIT_AUTHOR_IDENT")
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_SYSTEM=" + system,
		"GIT_CONFIG_GLOBAL=" + global}
	out, err := cmd.Output()
	// The identity ends with the time: "name <email> 1765700000 +0000".
	author, _, _ := strings.Cut(string(out), "> ")
	return author + ">", err
}

func TestGitCommitsWithTheHostsAuthor(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("needs git")
	}
	dir, system, repo := filepath.Join(t.TempDir(), "caspian"), filepath.Join(t.TempDir(), "gitconfig"), t.TempDir()
	if out, err := exec.Command(git, "init", "--quiet", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	// Without an author from the host, Caspian writes none, and Git asks.
	if err := writeGitConfig(dir, system, nil, protocol.GitUser{}, nil); err != nil {
		t.Fatal(err)
	}
	if author, err := gitAuthor(t, git, system, "/dev/null", repo); err == nil {
		t.Errorf("without user, Git has no author: got %q", author)
	}
	// Git reads back the exact text, whatever characters it holds.
	for _, user := range []protocol.GitUser{
		{Name: "Jane Doe", Email: "jane@organization1.example"},
		{Name: `Jane "JD" Doe \ Co; #1`, Email: "jane+caspian@organization1.example"},
		{Name: "Gonçalo Ñandú", Email: "g@organization1.example"},
	} {
		if err := writeGitConfig(dir, system, nil, user, nil); err != nil {
			t.Fatal(err)
		}
		want := user.Name + " <" + user.Email + ">"
		if author, err := gitAuthor(t, git, system, "/dev/null", repo); err != nil || author != want {
			t.Errorf("author = %q, %v; want %q", author, err, want)
		}
	}
	// The VM's own configuration wins over Caspian's.
	global := filepath.Join(t.TempDir(), "global")
	if err := os.WriteFile(global, []byte("[user]\n\temail = own@example.invalid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if author, err := gitAuthor(t, git, system, global, repo); err != nil ||
		author != "Gonçalo Ñandú <own@example.invalid>" {
		t.Errorf("with the VM's own email: %q, %v", author, err)
	}
	// A project that lost its Git service: the next boot writes without
	// credentials and author, and nothing of the earlier ones stays.
	github := protocol.GitRemoteUser{Remotes: []string{"https://github.com/**"},
		User: protocol.GitUser{Email: "jane@users.noreply.github.com"}}
	lines := []string{"https://oauth2:glpat-caspianplaceholder00000@gitlab.com"}
	user := protocol.GitUser{Name: "Jane Doe", Email: "jane@organization1.example"}
	if err := writeGitConfig(dir, system, lines, user, []protocol.GitRemoteUser{github}); err != nil {
		t.Fatal(err)
	}
	if err := writeGitConfig(dir, system, nil, protocol.GitUser{}, nil); err != nil {
		t.Fatal(err)
	}
	if author, err := gitAuthor(t, git, system, "/dev/null", repo); err == nil {
		t.Errorf("after the Git service is gone, Git has no author: got %q", author)
	}
	credentials, _ := os.ReadFile(filepath.Join(dir, "git-credentials"))
	remotes, _ := filepath.Glob(filepath.Join(dir, "gitconfig-remote-*"))
	if len(credentials) != 0 || len(remotes) != 0 {
		t.Errorf("after the Git service is gone: credentials %q, service files %q", credentials, remotes)
	}
}

func TestGitCommitsWithAServicesAuthorInItsRepositories(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("needs git")
	}
	dir, system := filepath.Join(t.TempDir(), "caspian"), filepath.Join(t.TempDir(), "gitconfig")
	user := protocol.GitUser{Name: "Jane Doe", Email: "jane@organization1.example"}
	github := protocol.GitRemoteUser{Remotes: []string{"https://github.com/**", "https://*@github.com/**",
		"https://github.com:443/**"},
		User: protocol.GitUser{Email: "jane@users.noreply.github.com"}}
	corp := protocol.GitRemoteUser{Remotes: []string{"https://git.organization1.example:8080/**"},
		User: protocol.GitUser{Name: "Jane at Work", Email: "jd@organization1.example"}}
	// The previous boot had three services with an author; this one has two.
	stale := protocol.GitRemoteUser{Remotes: []string{"https://example.org/**"}, User: user}
	if err := writeGitConfig(dir, system, nil, user, []protocol.GitRemoteUser{stale, stale, stale}); err != nil {
		t.Fatal(err)
	}
	if err := writeGitConfig(dir, system, nil, user, []protocol.GitRemoteUser{github, corp}); err != nil {
		t.Fatal(err)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "gitconfig-remote-*")); len(files) != 2 {
		t.Errorf("one file for each service with an author, and none of the previous boot: %v", files)
	}
	for remotes, want := range map[string]string{
		"":                                 "Jane Doe <jane@organization1.example>",
		"https://github.com/acme/x.git":    "Jane Doe <jane@users.noreply.github.com>",
		"https://oauth2@github.com/acme/x": "Jane Doe <jane@users.noreply.github.com>",
		// A URL that writes the default port has a pattern of its own.
		"https://github.com:443/acme/x.git":                        "Jane Doe <jane@users.noreply.github.com>",
		"https://git.organization1.example:8080/group/project.git": "Jane at Work <jd@organization1.example>",
		// A host that only starts like the service's is not the service's.
		"https://github.com.example.org/acme/x.git": "Jane Doe <jane@organization1.example>",
		// With remotes on two services, the later service's author wins.
		"https://git.organization1.example:8080/a.git https://github.com/a.git": "Jane at Work <jd@organization1.example>",
	} {
		checkAuthor(t, git, system, remotes, want)
	}
	// The later service wins as a whole: what its entry does not set comes
	// from user, not from the earlier service.
	if err := writeGitConfig(dir, system, nil, user, []protocol.GitRemoteUser{corp, github}); err != nil {
		t.Fatal(err)
	}
	checkAuthor(t, git, system, "https://git.organization1.example:8080/a.git https://github.com/a.git",
		"Jane Doe <jane@users.noreply.github.com>")
}

// checkAuthor checks Git's author in a new repository with the remotes
// given, separated by spaces.
func checkAuthor(t *testing.T, git, system, remotes, want string) {
	t.Helper()
	repo := t.TempDir()
	if out, err := exec.Command(git, "init", "--quiet", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	for i, remote := range strings.Fields(remotes) {
		name := "remote" + string(rune('a'+i))
		if out, err := exec.Command(git, "-C", repo, "remote", "add", name, remote).CombinedOutput(); err != nil {
			t.Fatalf("git remote add: %v: %s", err, out)
		}
	}
	if author, err := gitAuthor(t, git, system, "/dev/null", repo); err != nil || author != want {
		t.Errorf("with the remotes %q: author = %q, %v; want %q", remotes, author, err, want)
	}
}
