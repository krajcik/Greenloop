package engine

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

func buildRepoContext(repoRoot string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = 200_000
	}

	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	var b strings.Builder
	write := func(label string, s string, limit int) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		b.WriteString(label)
		b.WriteString(":\n")
		b.WriteString(truncateBytes(s, limit))
		b.WriteString("\n\n")
	}

	write("git.status", runGit(ctx, repoRoot, "status", "-sb"), maxBytes/4)
	write("git.diff_stat", runGit(ctx, repoRoot, "diff", "--stat"), maxBytes/5)
	// Keep a small diff preview; the agent should read specific files as needed.
	write("git.diff_preview", runGit(ctx, repoRoot, "diff", "--unified=2"), maxBytes/6)

	// File index helps the planner orient itself quickly.
	files := runGit(ctx, repoRoot, "ls-files")
	if strings.TrimSpace(files) == "" {
		// Fallback: show minimal tree via git status if repo is not fully initialized.
		files = runGit(ctx, repoRoot, "status", "--porcelain=v1")
	}
	write("files.index", files, maxBytes/3)

	out := strings.TrimSpace(b.String())
	if out == "" {
		return "(no repo context)"
	}
	return out
}

func runGit(ctx context.Context, repoRoot string, args ...string) string {
	argv := append([]string{"-C", repoRoot}, args...)
	cmd := exec.CommandContext(ctx, "git", argv...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		s := strings.TrimSpace(out.String())
		if s == "" {
			s = err.Error()
		}
		return fmt.Sprintf("(git %s failed: %s)", strings.Join(args, " "), s)
	}
	return out.String()
}

func truncateBytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n...(truncated)\n"
}
