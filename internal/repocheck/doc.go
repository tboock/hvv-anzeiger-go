// Package repocheck holds tests that guard files of the repository which no
// Go package reads at run time, such as the Home Assistant package.
//
// The tests fail when such a file and the Go code that it describes or
// consumes drift apart.
package repocheck
