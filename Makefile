.PHONY: create-avd run-emulator wait-emulator logcat-crashes

create-avd:
	echo "no" | avdmanager create avd -n my_emulator -k "system-images;android-34;google_apis;x86_64" -d "pixel_6" --force

run-emulator:
	emulator -avd my_emulator

wait-emulator:
	adb wait-for-device shell 'while [[ -z $$(getprop sys.boot_completed) ]]; do sleep 1; done;'

logcat-crashes:
	adb logcat | grep --line-buffered -E "AndroidRuntime|GoLog|io\.i2p\.portal"
