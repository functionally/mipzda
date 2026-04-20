.PHONY: all run tidy

SO := libs/libmipzda.so

all: $(SO)
	./gradlew compileKotlin

$(SO):
	$(MAKE) -C ../golib-cgo

# On NixOS, libGL.so.1 lives in the libglvnd Nix package, not on the default
# library path.  We locate it at build time via nix-build so the run target
# works both inside and outside `nix develop`.
LIBGLVND_DIR := $(shell nix-build '<nixpkgs>' -A libglvnd --no-out-link 2>/dev/null)/lib

run: $(SO)
	LD_LIBRARY_PATH="$(LIBGLVND_DIR):$(LD_LIBRARY_PATH)" ./gradlew run

tidy:
	$(MAKE) -C ../golib-cgo tidy
