export GO111MODULE := on
# Architecture of the Windows cross-build: amd64 or arm64.
WINDOWS_ARCH ?= amd64
WAILS := go run github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
# The release stamped into the binaries: the tag, or the commit after it ("v0.15.0-3-g9f707df"). The desktop apps' Taskfiles
# work it out the same way.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: test vet quality quality-report quality-tools server portalctl examc agent student student-windows proctor desktop desktop-test script-test student-client-test student-ui-test proctor-client-test proctor-ui-test demo-setup demo-server demo-student demo-proctor

test:
	go test -race ./...
	cd shared/clientwire && go test -race ./...
	cd shared/containerfile && go test -race ./...
	cd shared/examdoc && go test -race ./...
	cd shared/examimage && go test -race ./...
	cd shared/gradeoutput && go test -race ./...

vet:
	go vet ./...
	cd shared/clientwire && go vet ./...
	cd shared/containerfile && go vet ./...
	cd shared/examdoc && go vet ./...
	cd shared/examimage && go vet ./...
	cd shared/gradeoutput && go vet ./...

# Copies, long and complex functions and dead code (docs/code-quality.md). quality checks what this branch adds to main, committed
# or not, and fails on a new finding; quality-report lists all of them (the debt); quality-tools builds the pinned Go tools.
quality:
	python3 scripts/quality.py

quality-report:
	python3 scripts/quality.py --report

quality-tools:
	python3 scripts/quality.py --install-tools

student-client-test: server student
	cd apps/student && EXAM_SERVER_BINARY="$(CURDIR)/build/cbe-portal-server" go test -race ./internal/client

student-ui-test:
	cd apps/student/frontend && npm ci && npm test && npm run test:ui

server:
	mkdir -p build
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o build/cbe-portal-server ./cmd/server

# cbe-portalctl configures and runs a Linux server (docs/deployment-linux.md); the installer ships it, built the same way
# (scripts/installer/linux/build.sh). Run from build/ it uses the installation in /opt/cbe-portal: build/cbe-portalctl status.
portalctl:
	mkdir -p build
	CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "$(LDFLAGS)" -o build/cbe-portalctl ./cmd/cbe-portalctl

# examc checks an exam written in Markdown: build/examc exam.md (or -json to print what the proctor would import, or
# -fill answers.json to print the exam with those answers filled in). Given a folder that holds workspace.md it checks a
# workspace package instead: build/examc lab/ (see docs/workspace-format.md; -bundles dir writes its two archives, and -grade dir tries its grade).
examc:
	mkdir -p build
	cd shared/examdoc && CGO_ENABLED=0 go build -trimpath -o ../../build/examc ./cmd/examc

# cbe-agent is the first process of a student's container and cbe-agent-cli drives it without the exam server (workspace exams,
# docs/workspace/agent-protocol.md). Both are Linux programs. The agent is built as the installer builds it (static, no symbols, no build ID), so
# one of the same release is the same file; build/cbe-portalctl image check and image install use build/cbe-agent when no server is installed
# here (decision D-CB-9).
agent:
	mkdir -p build
	CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w -buildid= $(LDFLAGS)" -o build/cbe-agent ./cmd/cbe-agent
	CGO_ENABLED=0 GOOS=linux go build -trimpath -o build/cbe-agent-cli ./cmd/cbe-agent-cli

student:
	cd apps/student && $(WAILS) build

# student-windows cross-builds build/cbe-portal-student.exe from a Linux or macOS host (WINDOWS_ARCH=arm64 for ARM64). The
# Windows desktop links no CGO webview, so no Windows toolchain is needed; the binary is unsigned and has never run on Windows
# until it is tried there (see docs/deployment.md). The frontend and bindings are platform-neutral and come from the host;
# the bindings step analyses the host's own webview code, so it needs the host's cgo (GTK/WebKit) packages, like `make student`.
student-windows:
	mkdir -p build
	cd apps/student && $(WAILS) generate bindings -b -f '-tags bindings' ./cmd/student
	cd apps/student && npm --prefix frontend ci && npm --prefix frontend run build
	cd apps/student && CGO_ENABLED=0 GOOS=windows GOARCH=$(WINDOWS_ARCH) go build -trimpath -tags production -ldflags "$(LDFLAGS)" -o ../../build/cbe-portal-student.exe ./cmd/student

proctor:
	cd apps/proctor && $(WAILS) build

proctor-client-test: server proctor
	cd apps/proctor && EXAM_SERVER_BINARY="$(CURDIR)/build/cbe-portal-server" go test -race ./internal/dashboard

proctor-ui-test:
	cd apps/proctor/frontend && npm ci && npm test && npm run test:ui

desktop: student proctor

desktop-test: desktop
	cd apps/student && go test -race ./...
	cd apps/proctor && go test -race ./...
