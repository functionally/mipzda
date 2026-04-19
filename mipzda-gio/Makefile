.PHONY: all run tidy android-amd64 android-arm64

all: mipzda-gio

run: mipzda-gio
	./$<

mipzda-gio: main.go config.go document.go cert.go go.mod go.sum
	go build -buildvcs=false -o $@

android-amd64: main.go config.go document.go cert.go go.mod go.sum
	go run gioui.org/cmd/gogio -target android -arch amd64 -appid io.i2p.portal.gio -o mipzda-gio-amd64.apk .

android-arm64: main.go config.go document.go cert.go go.mod go.sum
	go run gioui.org/cmd/gogio -target android -arch arm64 -appid io.i2p.portal.gio -o mipzda-gio-arm64.apk .

tidy:
	go mod tidy
