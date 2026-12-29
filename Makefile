PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin

.PHONY: build test vet install

build:
	CGO_ENABLED=0 go build -o apollo ./cmd/apollo

test:
	CGO_ENABLED=0 go test ./...

vet:
	CGO_ENABLED=0 go vet ./...

install:
	install -d "$(DESTDIR)$(BINDIR)"
	CGO_ENABLED=0 go build -o "$(DESTDIR)$(BINDIR)/apollo" ./cmd/apollo
