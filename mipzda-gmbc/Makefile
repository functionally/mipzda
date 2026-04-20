.PHONY: all golib android desktop install-android launch-android logcat run tidy

all: golib android

golib:
	$(MAKE) -C golib

android:
	$(MAKE) -C android

desktop:
	$(MAKE) -C golib-cgo
	$(MAKE) -C desktop

run:
	$(MAKE) -C golib-cgo
	$(MAKE) -C desktop run

install-android:
	$(MAKE) -C android install-android

launch-android:
	$(MAKE) -C android launch-android

logcat:
	$(MAKE) -C android logcat

tidy:
	$(MAKE) -C golib tidy
	$(MAKE) -C golib-cgo tidy
