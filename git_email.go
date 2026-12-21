package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var publicProviders = map[string]bool{
	"gmail.com":      true,
	"yahoo.com":      true,
	"outlook.com":    true,
	"hotmail.com":    true,
	"icloud.com":     true,
	"aol.com":        true,
	"mail.com":       true,
	"protonmail.com": true,
	"proton.me":      true,
	"live.com":       true,
}

var noreplyDomains = []string{
	"users.noreply.github.com",
	"noreply.github.com",
	"users.noreply.gitlab.com",
	"users.noreply.codeberg.org",
	"noreply.localhost",
}

var secretPatterns = map[string]*regexp.Regexp{
	"Private Key":     regexp.MustCompile(`-----BEGIN (RSA |EC |OPENSSH |DSA )?PRIVATE KEY-----`),
	"AWS Access Key":  regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	"GitHub Token":    regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]{36,}`),
	"Generic API Key": regexp.MustCompile(`(?i)(api[_-]?key|secret[_-]?key|access[_-]?token)\s*[:=]\s*['"][A-Za-z0-9_\-]{16,}['"]`),
}

var sensitiveFileNames = []string{
	".env", ".env.local", ".env.production",
	"id_rsa", "id_ed25519", ".npmrc", ".pypirc",
}

var sensitiveExtensions = []string{
	".pem", ".key", ".p12", ".pfx", ".kdbx",
}

func main() {
	targetDir := flag.String("dir", ".", "Directory or Git repository to audit")
	scanSecrets := flag.Bool("secrets", true, "Scan tracked files for secrets and sensitive filenames")
	setNoreply := flag.String("set-noreply", "", "Set local repo user.email to this noreply address (e.g. 12345+user@users.noreply.github.com)")
	flag.Parse()

	absPath, err := filepath.Abs(*targetDir)
	if err != nil {
		fmt.Printf("Error resolving path: %v\n", err)
		os.Exit(1)
	}

	repos := findGitRepos(absPath)
	if len(repos) == 0 {
		fmt.Printf("No Git repositories found in: %s\n", absPath)
		return
	}

	fmt.Printf("Found %d Git repository(ies) to audit.\n", len(repos))

	for _, repo := range repos {
		auditRepo(repo, *scanSecrets, *setNoreply)
	}
}

func findGitRepos(root string) []string {
	var repos []string
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			repos = append(repos, filepath.Dir(path))
			return filepath.SkipDir
		}
		// Skip common heavy directories
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "vendor") {
			return filepath.SkipDir
		}
		return nil
	})
	return repos
}

func runGit(repoDir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = repoDir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &bytes.Buffer{}
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

func categorizeEmail(email string) string {
	lower := strings.ToLower(strings.TrimSpace(email))
	parts := strings.Split(lower, "@")
	if len(parts) != 2 {
		return "Invalid/Unknown"
	}
	domain := parts[1]

	for _, nr := range noreplyDomains {
		if domain == nr || strings.HasSuffix(domain, "."+nr) {
			return "Privacy-Safe (Noreply)"
		}
	}
	if publicProviders[domain] {
		return "Public Personal (Exposed)"
	}
	return "Corporate/Custom (Exposed)"
}

func auditRepo(repo string, checkSecrets bool, setNoreply string) {
	fmt.Printf("\n======================================================\n")
	fmt.Printf("REPO: %s\n", repo)
	fmt.Printf("======================================================\n")

	// 1. Apply local noreply fix if requested
	if setNoreply != "" {
		if _, err := runGit(repo, "config", "--local", "user.email", setNoreply); err != nil {
			fmt.Printf("[!] Failed to set local user.email: %v\n", err)
		} else {
			fmt.Printf("[+] Updated local user.email -> %s\n", setNoreply)
		}
	}

	// 2. Git Config Privacy Check
	fmt.Println("\n[1] Git Config & Signing")
	userName, _ := runGit(repo, "config", "user.name")
	userEmail, _ := runGit(repo, "config", "user.email")
	gpgSign, _ := runGit(repo, "config", "commit.gpgsign")

	emailStatus := categorizeEmail(userEmail)
	fmt.Printf("  Active user.name  : %s\n", emptyFallback(userName, "(not set)"))
	fmt.Printf("  Active user.email : %s  [%s]\n", emptyFallback(userEmail, "(not set)"), emailStatus)
	if gpgSign == "true" {
		fmt.Println("  Commit Signing    : Enabled")
	} else {
		fmt.Println("  Commit Signing    : Disabled (consider enabling commit.gpgsign)")
	}

	// 3. Commit History Email & Timezone Audit
	fmt.Println("\n[2] Commit History Identities & Timezones")
	logOut, err := runGit(repo, "log", "--all", "--format=%ae|%ce|%ai")
	if err != nil || logOut == "" {
		fmt.Println("  No commits found.")
	} else {
		emailCounts := make(map[string]int)
		timezones := make(map[string]int)

		scanner := bufio.NewScanner(strings.NewReader(logOut))
		for scanner.Scan() {
			parts := strings.Split(scanner.Text(), "|")
			if len(parts) < 3 {
				continue
			}
			authorEmail := strings.ToLower(strings.TrimSpace(parts[0]))
			committerEmail := strings.ToLower(strings.TrimSpace(parts[1]))
			dateFields := strings.Fields(parts[2])

			if authorEmail != "" {
				emailCounts[authorEmail]++
			}
			if committerEmail != "" && committerEmail != authorEmail {
				emailCounts[committerEmail]++
			}
			if len(dateFields) >= 3 {
				tz := dateFields[2] // e.g., +0530
				timezones[tz]++
			}
		}

		emails := make([]string, 0, len(emailCounts))
		for e := range emailCounts {
			emails = append(emails, e)
		}
		sort.Strings(emails)

		exposedCount := 0
		for _, e := range emails {
			cat := categorizeEmail(e)
			if strings.Contains(cat, "Exposed") {
				exposedCount++
			}
			fmt.Printf("  %-35s | %-26s | %d commit(s)\n", e, cat, emailCounts[e])
		}

		if len(emails) > 1 {
			fmt.Printf("  [!] Warning: %d distinct emails found in history (possible identity mixing).\n", len(emails))
		}
		if exposedCount > 0 {
			fmt.Println("  [i] Tip: To scrub exposed emails from history, use 'git filter-repo --email-callback'.")
		}

		// Timezone summary
		tzList := make([]string, 0, len(timezones))
		for tz, count := range timezones {
			tzList = append(tzList, fmt.Sprintf("%s (%d)", tz, count))
		}
		sort.Strings(tzList)
		fmt.Printf("  Exposed Timezones : %s\n", strings.Join(tzList, ", "))
	}

	// 4. Tracked Sensitive Files & Secrets Scan
	if checkSecrets {
		fmt.Println("\n[3] Tracked Sensitive Files & Potential Secrets")
		filesOut, err := runGit(repo, "ls-files")
		if err != nil || filesOut == "" {
			fmt.Println("  No tracked files.")
			return
		}

		trackedFiles := strings.Split(filesOut, "\n")
		findings := 0

		for _, relFile := range trackedFiles {
			relFile = strings.TrimSpace(relFile)
			if relFile == "" {
				continue
			}

			// Check filename/extension
			base := filepath.Base(relFile)
			ext := strings.ToLower(filepath.Ext(relFile))
			for _, sf := range sensitiveFileNames {
				if base == sf {
					fmt.Printf("  [!] Sensitive file tracked: %s\n", relFile)
					findings++
				}
			}
			for _, se := range sensitiveExtensions {
				if ext == se {
					fmt.Printf("  [!] Key/Cert file tracked : %s\n", relFile)
					findings++
				}
			}

			// Scan small text files (< 512KB) for secret patterns
			fullPath := filepath.Join(repo, relFile)
			info, err := os.Stat(fullPath)
			if err != nil || info.IsDir() || info.Size() > 512*1024 {
				continue
			}

			content, err := os.ReadFile(fullPath)
			if err != nil || bytes.IndexByte(content, 0) != -1 {
				continue // skip binary files
			}

			text := string(content)
			for label, re := range secretPatterns {
				if re.MatchString(text) {
					fmt.Printf("  [!] Potential %-15s in %s\n", label, relFile)
					findings++
				}
			}
		}

		if findings == 0 {
			fmt.Println("  Clean: No obvious sensitive files or hardcoded secrets detected.")
		}
	}
}

func emptyFallback(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}
