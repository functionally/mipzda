.PHONY: all tidy create-avd run-emulator wait-emulator install-android launch-android

all: mipzda-fyne mipzda-fyne-amd64.apk mipzda-fyne-arm64.apk

run: mipzda-fyne
	./$<

mipzda-fyne: main.go go.mod go.sum
	go build -buildvcs=false -o $@

mipzda-fyne-amd64.apk: main.go go.mod go.sum
	go run fyne.io/fyne/v2/cmd/fyne package -os android/amd64 -appID io.i2p.portal -name mipzda-fyne-amd64

mipzda-fyne-arm64.apk: main.go go.mod go.sum
	go run fyne.io/fyne/v2/cmd/fyne package -os android/arm64 -appID io.i2p.portal -name mipzda-fyne-arm64

tidy:
	go mod tidy

create-avd:
	echo "no" | avdmanager create avd -n my_emulator -k "system-images;android-34;google_apis;x86_64" --force

run-emulator:
	emulator -avd my_emulator &

wait-emulator:
	adb wait-for-device shell 'while [[ -z $$(getprop sys.boot_completed) ]]; do sleep 1; done;'

install-android: mipzda-fyne-amd64.apk wait-emulator
	adb install -r mipzda-fyne-amd64.apk

launch-android: install-android
	adb shell monkey -p io.i2p.portal -c android.intent.category.LAUNCHER 1
