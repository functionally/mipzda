.PHONY: all golib android install-android launch-android logcat tidy

all: golib android

golib:
	$(MAKE) -C golib

android:
	$(MAKE) -C android

install-android:
	$(MAKE) -C android install-android

launch-android:
	$(MAKE) -C android launch-android

logcat:
	$(MAKE) -C android logcat

tidy:
	$(MAKE) -C golib tidy
