.PHONY: all tidy install-android launch-android logcat

all: mipzda mipzda_fyne_amd64.apk mipzda_fyne_arm64.apk

run: mipzda
	./$<

mipzda: main.go go.mod go.sum
	go build -buildvcs=false -o $@

mipzda_fyne_amd64.apk: main.go go.mod go.sum
	go run fyne.io/fyne/v2/cmd/fyne package -os android/amd64 -appID io.i2p.portal -name $(basename $@)

mipzda_fyne_arm64.apk: main.go go.mod go.sum
	go run fyne.io/fyne/v2/cmd/fyne package -os android/arm64 -appID io.i2p.portal -name $(basename $@)

tidy:
	go mod tidy

install-android: mipzda_fyne_amd64.apk
	adb wait-for-device shell 'while [[ -z $$(getprop sys.boot_completed) ]]; do sleep 1; done;'
	adb install -r mipzda_fyne_amd64.apk

launch-android: install-android
	adb shell monkey -p io.i2p.portal -c android.intent.category.LAUNCHER 1

logcat:
	adb logcat | grep --line-buffered -E "io\.i2p\.portal|GoLog|AndroidRuntime"
