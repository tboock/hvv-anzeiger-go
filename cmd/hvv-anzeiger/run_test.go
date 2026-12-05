package main

import (
	"bytes"
	"context"
)

// A result is what one invocation of the program produced.
type result struct {
	Status int
	Stdout string
	Stderr string
}

// invoke runs the program as main does, with args as its command line and
// vars as its environment variables.
func invoke(vars map[string]string, args ...string) result {
	var stdout, stderr bytes.Buffer
	status := run(context.Background(), args, env{
		stdout: &stdout,
		stderr: &stderr,
		getenv: func(name string) string { return vars[name] },
	})
	return result{Status: status, Stdout: stdout.String(), Stderr: stderr.String()}
}
