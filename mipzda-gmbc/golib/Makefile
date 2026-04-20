.PHONY: all tidy

GOPATH_BIN := $(shell go env GOPATH)/bin
GOMOBILE   := $(GOPATH_BIN)/gomobile
GOBIND     := $(GOPATH_BIN)/gobind
AAR        := ../android/app/libs/mipzda.aar

GO_SRCS := mipzda.go document.go cert.go config.go tools.go go.mod go.sum

all: $(AAR)

$(GOMOBILE):
	go install golang.org/x/mobile/cmd/gomobile@latest

$(GOBIND):
	go install golang.org/x/mobile/cmd/gobind@latest

$(AAR): $(GO_SRCS) $(GOMOBILE) $(GOBIND)
	PATH="$(GOPATH_BIN):$$PATH" $(GOMOBILE) bind \
	    -target android \
	    -androidapi 24 \
	    -o $(AAR) \
	    .

tidy:
	go mod tidy
