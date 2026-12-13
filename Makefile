BINARY=gremul8

.PHONY: all clean

all: $(BINARY)

clean:
	rm -f $(BINARY)

$(BINARY): mod-tidy $(shell find -name '*.go')
	go build -o $(BINARY) ./cmd/$(BINARY)

.PHONY: test mod-tidy

test: mod-tidy
	go test -v ./...
	
mod-tidy:
	go mod tidy
