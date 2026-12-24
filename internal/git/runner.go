package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	LocalTimeout      = 15 * time.Second
	RemoteTimeout     = 60 * time.Second
	PushRemoteTimeout = 180 * time.Second
	CloneTimeout      = 300 * time.Second
)

// RunGit executes git safely using an argument slice, non-interactive prompt suppression,
// stable C locale output, and core.quotepath=false so UTF-8 paths remain unescaped.
func RunGit(ctx context.Context, repoPath string, args ...string) (string, string, int, error) {
	return runGitWithTimeout(ctx, repoPath, LocalTimeout, nil, nil, args...)
}

// RunGitWithStdin executes git with the given string piped to stdin (e.g. `git blame --contents -`).
func RunGitWithStdin(ctx context.Context, repoPath, stdin string, args ...string) (string, string, int, error) {
	return runGitWithTimeoutAndStdin(ctx, repoPath, LocalTimeout, nil, nil, &stdin, args...)
}

// RunGitRemote executes remote git operations with a longer timeout.
func RunGitRemote(ctx context.Context, repoPath string, args ...string) (string, string, int, error) {
	return runGitWithTimeout(ctx, repoPath, RemoteTimeout, nil, nil, args...)
}

// RunGitRemoteStream executes a remote git command with extended timeout and streams
// carriage-return / newline delimited stderr progress lines as they arrive.
func RunGitRemoteStream(ctx context.Context, repoPath string, onStderrLine func(string), args ...string) (string, string, int, error) {
	return runGitWithTimeout(ctx, repoPath, PushRemoteTimeout, nil, onStderrLine, args...)
}

type lineStreamWriter struct {
	buf    *bytes.Buffer
	line   bytes.Buffer
	onLine func(string)
}

func (w *lineStreamWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	if w.onLine == nil {
		return len(p), nil
	}
	for _, b := range p {
		if b == '\r' || b == '\n' {
			if w.line.Len() > 0 {
				if s := strings.TrimSpace(w.line.String()); s != "" {
					w.onLine(s)
				}
				w.line.Reset()
			}
		} else {
			w.line.WriteByte(b)
		}
	}
	return len(p), nil
}

func (w *lineStreamWriter) Flush() {
	if w.onLine != nil && w.line.Len() > 0 {
		if s := strings.TrimSpace(w.line.String()); s != "" {
			w.onLine(s)
		}
		w.line.Reset()
	}
}

func runGitWithTimeout(ctx context.Context, repoPath string, timeout time.Duration, extraEnv []string, onStderrLine func(string), args ...string) (string, string, int, error) {
	return runGitWithTimeoutAndStdin(ctx, repoPath, timeout, extraEnv, onStderrLine, nil, args...)
}

func runGitWithTimeoutAndStdin(ctx context.Context, repoPath string, timeout time.Duration, extraEnv []string, onStderrLine func(string), stdin *string, args ...string) (string, string, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	fullArgs := make([]string, 0, len(args)+2)
	fullArgs = append(fullArgs, "-c", "core.quotepath=false")
	fullArgs = append(fullArgs, args...)

	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	if repoPath != "" {
		cmd.Dir = repoPath
	}
	if stdin != nil {
		cmd.Stdin = strings.NewReader(*stdin)
	}
	configureCmd(cmd)

	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	if len(extraEnv) > 0 {
		env = append(env, extraEnv...)
	}
	cmd.Env = env

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	var streamW *lineStreamWriter
	if onStderrLine != nil {
		streamW = &lineStreamWriter{buf: &stderr, onLine: onStderrLine}
		cmd.Stderr = streamW
	} else {
		cmd.Stderr = &stderr
	}

	startedAt := time.Now()
	err := cmd.Run()
	if streamW != nil {
		streamW.Flush()
	}
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}
	outStr := stdout.String()
	errStr := stderr.String()
	recordCommandLog(repoPath, args, outStr, errStr, exitCode, err, time.Since(startedAt))
	return outStr, errStr, exitCode, err
}

// DetectGitVersion checks if system git is available and returns its version string.
func DetectGitVersion(ctx context.Context) (string, error) {
	out, stderr, _, err := RunGit(ctx, "", "--version")
	if err != nil {
		if stderr != "" {
			return "", errors.New(strings.TrimSpace(stderr))
		}
		return "", err
	}
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(out), "git version ")), nil
}
