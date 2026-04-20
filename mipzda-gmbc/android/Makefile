.PHONY: all install-android launch-android logcat

AAR := app/libs/mipzda.aar
APK := app/build/outputs/apk/debug/app-debug.apk

all: $(APK)

# Allow `make` from this directory to build the .aar if it is absent.
$(AAR):
	$(MAKE) -C ../golib

local.properties:
	printf 'sdk.dir=%s\n' "$$ANDROID_HOME" > $@

$(APK): $(AAR) local.properties
	gradle assembleDebug \
	    -Pandroid.aapt2FromMavenOverride="$$ANDROID_HOME/build-tools/35.0.0/aapt2"

install-android: $(APK)
	adb wait-for-device shell 'while [[ -z $$(getprop sys.boot_completed) ]]; do sleep 1; done;'
	adb install -r $(APK)

launch-android: install-android
	adb shell monkey -p io.i2p.portal.gmbc -c android.intent.category.LAUNCHER 1

logcat:
	adb logcat | grep --line-buffered -E "io\.i2p\.portal\.gmbc|GoLog|AndroidRuntime"
