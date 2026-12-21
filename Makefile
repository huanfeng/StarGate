# Go 工具链通过 docker 提供(本机未安装 go)
GO_IMAGE ?= golang:1.26-alpine
DOCKER_GO = docker run --rm --user $(shell id -u):$(shell id -g) -e GOCACHE=/tmp/gocache -v $(CURDIR):/src -w /src -e CGO_ENABLED=0 $(GO_IMAGE)

VERSION ?= $(shell cat VERSION)
LDFLAGS = -s -w -X stargate/internal/version.Version=$(VERSION)

.PHONY: build test vet fmt e2e windows
build:
	$(DOCKER_GO) go build -trimpath -ldflags "$(LDFLAGS)" -o bin/stargate ./cmd/stargate

# Windows 客户端(托盘 + Web 配置),依赖已 vendor,可离线构建;产物 dist/stargate-<版本>-windows-<arch>.zip
WIN_ARCH ?= amd64
windows:
	$(DOCKER_GO) sh -c 'GOOS=windows GOARCH=$(WIN_ARCH) go build -trimpath -ldflags "$(LDFLAGS) -H=windowsgui" -o dist/windows-$(WIN_ARCH)/stargate.exe ./cmd/stargate'
	cp packaging/windows/README.txt dist/windows-$(WIN_ARCH)/
	cd dist/windows-$(WIN_ARCH) && python3 -m zipfile -c ../stargate-$(VERSION)-windows-$(WIN_ARCH).zip stargate.exe README.txt
test:
	$(DOCKER_GO) go test ./...
# 端到端测试:需要真实 xray 与 geodata,XRAY_DIR 目录内含 xray、geoip.dat、geosite.dat
XRAY_DIR ?= /opt/stargate/xray/current
e2e:
	docker run --rm --user $(shell id -u):$(shell id -g) -e GOCACHE=/tmp/gocache -v $(CURDIR):/src -v $(XRAY_DIR):/xray:ro -w /src -e CGO_ENABLED=0 \
		-e STARGATE_XRAY_BIN=/xray/xray -e STARGATE_XRAY_ASSETS=/xray $(GO_IMAGE) go test -count=1 -run 'E2E' -v ./internal/...
vet:
	$(DOCKER_GO) go vet ./...
fmt:
	$(DOCKER_GO) gofmt -w .

# 构建前端到 internal/httpapi/static(通过 node 容器)
# 前端依赖 @star/ui 来自 GitHub(github:huanfeng/starui#tag),构建镜像里需要 git。
WEB_IMAGE ?= stargate-web-build
.PHONY: web web-image
web-image:
	@docker image inspect $(WEB_IMAGE) >/dev/null 2>&1 || printf 'FROM node:22-alpine\nRUN apk add --no-cache git && npm i -g pnpm\n' | docker build -q -t $(WEB_IMAGE) - >/dev/null
web: web-image
	docker run --rm -v $(CURDIR):/src -e HOME=/tmp --user $(shell id -u):$(shell id -g) $(WEB_IMAGE) sh /src/scripts/web-build.sh
