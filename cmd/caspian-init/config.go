//go:build linux

// The guest's configuration from the host.
//
// The host process sends it over vsock at every boot, and the guest applies it in the root file
// system.
//
// Key responsibilities:
//
//   - Trust: the instance authority's certificate goes into the system trust store, replacing the
//     previous start's.
//   - Environment: the services' variables in Caspian's block of /etc/environment, keeping the
//     image's own lines.
//   - Git: the placeholders in /etc/caspian/git-credentials, which Git reads with its store helper
//     and never rewrites, and the author of commits, in the configuration that the system's
//     includes.
//   - config.yaml: the instance's configuration in /etc/caspian, owned by root and readable by
//     all.

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"caspian/internal/protocol"
)

// Where the configuration goes in the guest.
const (
	authorityFile = "/usr/local/share/ca-certificates/caspian-instance.crt"
	systemBundle  = "/etc/ssl/certs/ca-certificates.crt"
	environment   = "/etc/environment"
	// caspianEtc holds Git's credentials file and the configuration that
	// reads it and names the author; systemGitConfig includes that
	// configuration.
	caspianEtc      = "/etc/caspian"
	systemGitConfig = "/etc/gitconfig"
)

// writeConfigFile writes the instance's configuration file, config.yaml in
// dir, owned by root and readable by all, so agents and boot hooks can read
// it; it is written again at every boot.
func writeConfigFile(dir, text string) error {
	if text == "" {
		return nil
	}
	// The folder may exist already, private to root (see writeGitConfig).
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, "config.yaml"), []byte(text), 0o644)
}

// gitHelperConfig returns Git's configuration that reads the credentials
// file with Git's store helper for lookups only: Git never rewrites the file
// after a success, nor removes a line after a rejection.
func gitHelperConfig(credentials string) string {
	return "# Written by Caspian at every boot: Git gets the services' placeholders from\n" +
		"# " + credentials + ", which it only reads.\n" +
		"[credential]\n" +
		"\thelper = \"!f() { if [ \\\"$1\\\" = get ]; then git credential-store --file=" + credentials +
		" get; fi; }; f\"\n"
}

// gitUserConfig returns Git's configuration of the author of commits, or ""
// when the host names none: Git then asks for one at the first commit, as it
// does without Caspian. It is at Git's system level, so the VM's own
// `git config --global` and a repository's setting win.
func gitUserConfig(user protocol.GitUser) string {
	if user.Name == "" && user.Email == "" {
		return ""
	}
	text := "# Written by Caspian at every boot: the author of commits, from the instance's configuration\n" +
		"# (/etc/caspian/config.yaml).\n[user]\n"
	if user.Name != "" {
		text += "\tname = " + gitQuote(user.Name) + "\n"
	}
	if user.Email != "" {
		text += "\temail = " + gitQuote(user.Email) + "\n"
	}
	return text
}

// gitRemoteInclude returns the lines of Git's configuration that include
// file in the repositories with a remote whose URL matches one of patterns.
// They come after the author of every repository, so what file sets wins.
func gitRemoteInclude(patterns []string, file string) string {
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	text := ""
	for _, pattern := range patterns {
		text += "[includeIf \"hasconfig:remote.*.url:" + quote.Replace(pattern) + "\"]\n\tpath = " + gitQuote(file) + "\n"
	}
	return text
}

// gitQuote writes a value so that Git's configuration reads the same text
// back: in quotes, with the characters that Git reads specially escaped.
func gitQuote(text string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`).Replace(text) + `"`
}

// Lines that mark Caspian's part of /etc/environment, so it can be replaced
// at every boot without touching the image's own lines.
const (
	envBegin = "# BEGIN caspian (written at boot, do not edit)"
	envEnd   = "# END caspian"
)

// applyHostConfig applies the host's configuration in the root file system:
// the authority's certificate, Git's configuration and the services'
// environment. Git's configuration and the environment are written at every
// boot, also when the host sends nothing for them: the root file system is
// kept between boots, and a project that lost its services must not keep
// their credentials, author and variables.
func applyHostConfig(config protocol.GuestConfig) error {
	if config.AuthorityPEM != "" {
		if err := trustAuthority(config.AuthorityPEM); err != nil {
			return err
		}
	}
	err := writeGitConfig(caspianEtc, systemGitConfig, config.GitCredentials, config.GitUser, config.GitRemoteUsers)
	if err != nil {
		return err
	}
	return writeEnvironment(environment, config)
}

// writeGitConfig writes the services' lines of git-credentials and Caspian's
// Git configuration, which reads them and names the author of commits, user,
// and the authors of the services' own repositories, remoteUsers, into dir,
// and makes the system's Git configuration include it once, keeping the
// image's own settings.
func writeGitConfig(dir, systemConfig string, lines []string, user protocol.GitUser,
	remoteUsers []protocol.GitRemoteUser) error {
	// The folder may exist already, private to root, as the parent of the
	// SSH host key's folder (which stays private): dev's Git must read it.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	content := ""
	if len(lines) > 0 {
		content = strings.Join(lines, "\n") + "\n"
	}
	credentials := filepath.Join(dir, "git-credentials")
	if err := os.WriteFile(credentials, []byte(content), 0o644); err != nil {
		return err
	}
	// One file for each service with an author of its own, which Git
	// includes for that service's repositories; the files of the previous
	// boot go first, since the services may have changed.
	old, err := filepath.Glob(filepath.Join(dir, "gitconfig-remote-*"))
	if err != nil {
		return err
	}
	for _, file := range old {
		if err := os.Remove(file); err != nil {
			return err
		}
	}
	config := gitHelperConfig(credentials) + gitUserConfig(user)
	for i, remote := range remoteUsers {
		// A service's file holds the whole author, with what the entry does
		// not set taken from user: Git merges the included files value by
		// value, so in a repository with remotes on two services, a name
		// that only the earlier service sets would otherwise stay.
		author := remote.User
		if author.Name == "" {
			author.Name = user.Name
		}
		if author.Email == "" {
			author.Email = user.Email
		}
		file := filepath.Join(dir, fmt.Sprintf("gitconfig-remote-%d", i))
		if err := os.WriteFile(file, []byte(gitUserConfig(author)), 0o644); err != nil {
			return err
		}
		config += gitRemoteInclude(remote.Remotes, file)
	}
	own := filepath.Join(dir, "gitconfig")
	if err := os.WriteFile(own, []byte(config), 0o644); err != nil {
		return err
	}
	existing, err := os.ReadFile(systemConfig)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	include := "\tpath = " + own + "\n"
	if strings.Contains(string(existing), include) {
		return nil
	}
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		existing = append(existing, '\n')
	}
	return os.WriteFile(systemConfig, append(existing, "[include]\n"+include...), 0o644)
}

// fetchConfig reads the GuestConfig the host sends on its configuration port,
// retrying briefly while the host process starts.
func fetchConfig() (protocol.GuestConfig, error) {
	var lastErr error
	for range 20 {
		host, err := dialHost(protocol.PortConfig)
		if err != nil {
			lastErr = err
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var config protocol.GuestConfig
		err = json.NewDecoder(host).Decode(&config)
		_ = host.Close()
		if err != nil {
			return protocol.GuestConfig{}, fmt.Errorf("read the host's configuration: %w", err)
		}
		return config, nil
	}
	return protocol.GuestConfig{}, fmt.Errorf("no configuration from the host: %w", lastErr)
}

// trustAuthority adds the instance authority to the system trust store,
// replacing the one of the previous start.
func trustAuthority(pem string) error {
	if err := os.MkdirAll("/usr/local/share/ca-certificates", 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(authorityFile, []byte(pem), 0o644); err != nil {
		return err
	}
	return runCommand("/usr/sbin/update-ca-certificates", "--fresh")
}

// writeEnvironment replaces Caspian's block in /etc/environment, which every
// SSH login reads: the services' variables, and the variables that make tools
// with their own list of authorities use the system's.
func writeEnvironment(path string, config protocol.GuestConfig) error {
	vars := map[string]string{}
	for k, v := range config.Env {
		vars[k] = v
	}
	if config.AuthorityPEM != "" {
		for _, k := range []string{"NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE", "SSL_CERT_FILE"} {
			vars[k] = systemBundle
		}
	}
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var lines []string
	inBlock := false
	for _, line := range strings.Split(strings.TrimRight(string(existing), "\n"), "\n") {
		switch {
		case line == envBegin:
			inBlock = true
		case line == envEnd:
			inBlock = false
		case !inBlock && line != "":
			lines = append(lines, line)
		}
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines = append(lines, envBegin)
	for _, k := range keys {
		lines = append(lines, fmt.Sprintf("%s=%q", k, vars[k]))
	}
	lines = append(lines, envEnd)
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}
