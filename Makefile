BINARY := wxdl
# 发布版由 .github/workflows/release.yml 从 tag 注入；本地构建默认 dev。
VERSION ?= dev
LDFLAGS := -s -w -X wxdl/internal/update.Version=$(VERSION)

.PHONY: build test fmt vet clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/wxdl

test:
	go test ./...

fmt:
	gofmt -w .

vet:
	go vet ./...

clean:
	rm -f $(BINARY)
