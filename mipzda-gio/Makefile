.PHONY: all run tidy install-android launch-android logcat

all: mipzda mipzda_gio_amd64.apk mipzda_gio_arm64.apk

run: mipzda
	./$<

mipzda: main.go config.go document.go cert.go go.mod go.sum
	go build -buildvcs=false -o $@

mipzda_gio_amd64.apk: main.go config.go document.go cert.go go.mod go.sum
	go run gioui.org/cmd/gogio -target android -arch amd64 -appid io.i2p.portal.gio -tags noopengl -o $@ .

mipzda_gio_arm64.apk: main.go config.go document.go cert.go go.mod go.sum
	go run gioui.org/cmd/gogio -target android -arch amd64 -appid io.i2p.portal.gio -o $@ .

tidy:
	go mod tidy

install-android: mipzda_gio_amd64.apk
	adb wait-for-device shell 'while [[ -z $$(getprop sys.boot_completed) ]]; do sleep 1; done;'
	adb install -r $<

launch-android: install-android
	adb shell monkey -p io.i2p.portal.gio -c android.intent.category.LAUNCHER 1

logcat:
	adb logcat | grep --line-buffered -E "io\.i2p\.portal\.gio|GoLog|AndroidRuntime"
