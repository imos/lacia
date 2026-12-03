# The way in for a clone of lacia, and the build of a release.
#
# make install builds the binary with the Go of this machine and hands it to
# lacia setup, which puts it in place. lacia update runs the same target again.
#
# make dist builds what a release carries: a binary for each platform, the
# list of releases an installed lacia reads to tell its owner of an update
# (lacia-releases.json, made from docs/releases), and SHA256SUMS. The release
# workflow runs it on a tag; anyone can run it on a clean clone of the same
# tag and compare SHA256SUMS with the release, as the build depends only on
# the commit, the version and the Go of the toolchain line of go.mod.
#
# make verify does that comparison on a clone of the public repository with
# a version tag checked out: it runs make dist, compares SHA256SUMS with the
# release, and asks gh whether GitHub attested the files and published the
# release as immutable.

.PHONY: install dist verify test

# The repository whose releases make verify compares with.
REPO := imos/lacia-system

# The Go of a release. GOTOOLCHAIN makes the go command fetch it when the Go
# of this machine is another version.
TOOLCHAIN := $(shell awk '$$1 == "toolchain" { print $$2 }' go.mod)
# The Windows binaries end in .exe, which Windows needs to run them.
PLATFORMS := darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/arm64

install:
	@command -v go >/dev/null 2>&1 || { echo "Goが見つかりません。https://go.dev/dl/ から入れてから、もう1度実行してください。"; exit 1; }
	@set -e; build=$$(mktemp -d); trap 'rm -rf "$$build"' 0; \
	go build -o "$$build/lacia" ./cmd/lacia; \
	"$$build/lacia" setup $(SETUP)

dist:
	@case "$(VERSION)" in v[0-9]*) ;; *) echo "VERSIONに、v0.1.0のようなバージョンを指定してください。"; exit 1;; esac
	@test -z "$$(git status --porcelain)" || { echo "コミットしていない変更があります。リリースのビルドは、変更のないクローンで行います。"; exit 1; }
	@set -e; rm -rf dist; mkdir dist; \
	GOTOOLCHAIN=$(TOOLCHAIN) go run ./tools/releases -version "$(VERSION)" > dist/lacia-releases.json; \
	for p in $(PLATFORMS); do \
		ext=; [ "$${p%/*}" = windows ] && ext=.exe; \
		GOTOOLCHAIN=$(TOOLCHAIN) CGO_ENABLED=0 GOOS=$${p%/*} GOARCH=$${p#*/} \
			go build -trimpath -buildvcs=true -ldflags "-X main.release=$(VERSION)" -o "dist/lacia-$${p%/*}-$${p#*/}$$ext" ./cmd/lacia; \
	done; \
	cd dist; if command -v sha256sum >/dev/null; then sha256sum lacia-*; else shasum -a 256 lacia-*; fi > SHA256SUMS; cat SHA256SUMS

verify:
	@command -v gh >/dev/null 2>&1 || { echo "ghが見つかりません。https://cli.github.com/ から入れてから、もう1度実行してください。"; exit 1; }
	@set -e; v='$(VERSION)'; \
	if [ -z "$$v" ]; then v=$$(git describe --exact-match --tags HEAD 2>/dev/null || true); fi; \
	case "$$v" in v[0-9]*) ;; *) echo "バージョンのタグを取り出したクローンで実行するか、VERSIONにv0.1.0のようなバージョンを指定してください。"; exit 1;; esac; \
	if [ "$$(git rev-parse HEAD)" != "$$(git rev-parse -q --verify "$$v^{commit}" || true)" ]; then \
		echo "いまのコミットは、$${v}のタグのコミットではありません。「git checkout $${v}」を実行してから、もう1度実行してください。"; exit 1; \
	fi; \
	$(MAKE) --no-print-directory dist VERSION="$$v"; \
	curl -fsSL "https://github.com/$(REPO)/releases/download/$$v/SHA256SUMS" | diff - dist/SHA256SUMS || { echo "$${v}のリリースのSHA256SUMSと、手元のビルドが違います。"; exit 1; }; \
	for f in dist/lacia-*; do gh attestation verify "$$f" -R $(REPO); done; \
	gh release verify "$$v" -R $(REPO); \
	echo "$${v}のリリースは、手元のビルドと同じです。$(REPO)のワークフローが作り、変えられない状態で公開されています。"

test:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo "gofmtで整えていないファイルがあります。"; exit 1; }
	go vet ./...
	go test ./...
