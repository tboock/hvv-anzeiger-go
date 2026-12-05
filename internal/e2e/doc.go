// Package e2e holds the smoke test of the container image.
//
// The test drives Docker and therefore only builds with the tag "smoke":
//
//	docker build -t hvv-backend .
//	go test -tags smoke ./internal/e2e
//
// The part that drives Compose needs a Linux host with a running Docker
// daemon: it reads the service process and the owners of the data files, and
// one of the Compose files it checks uses the host network. The part that
// runs the program as a process works wherever Go runs.
package e2e
