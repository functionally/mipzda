.PHONY: all tidy create-avd run-emulator wait-emulator install-android launch-android

all: hello-fyne hello_fyne.apk

hello-fyne: main.go go.mod go.sum
	go build -buildvcs=false -o $@

hello_fyne.apk: main.go go.mod go.sum
	go run fyne.io/fyne/v2/cmd/fyne package -os android -appID io.i2p.portal

tidy:
	go mod tidy

create-avd:
	echo "no" | avdmanager create avd -n my_emulator -k "system-images;android-34;google_apis;x86_64" --force

run-emulator:
	emulator -avd my_emulator &

wait-emulator:
	adb wait-for-device shell 'while [[ -z $$(getprop sys.boot_completed) ]]; do sleep 1; done;'

install-android: hello_fyne.apk wait-emulator
	adb install -r hello_fyne.apk

launch-android: install-android
	adb shell monkey -p io.i2p.portal -c android.intent.category.LAUNCHER 1
