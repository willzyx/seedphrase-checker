# Everything runs inside one pinned Docker image; see versions.env for inputs.
include versions.env
export

IMAGE  := seedcheck-build
DOCKER := docker run --rm --user $(shell id -u):$(shell id -g) -v $(CURDIR):/src $(IMAGE)
# Compile and test steps get no network at all.
OFFLINE := docker run --rm --network none --user $(shell id -u):$(shell id -g) -v $(CURDIR):/src

.PHONY: all image fetch fetch-ventoy build qemu-test test clean

all: image fetch build qemu-test

image:
	docker build -q -t $(IMAGE) \
	  --build-arg DEBIAN_IMAGE=$(DEBIAN_IMAGE) --build-arg DEBIAN_SNAPSHOT=$(DEBIAN_SNAPSHOT) \
	  --build-arg GO_VERSION=$(GO_VERSION) --build-arg GO_SHA256=$(GO_SHA256) .

# The only step that touches the network: download + PGP-verify kernel sources.
fetch:
	$(DOCKER) scripts/fetch-kernel.sh

# Optional: Ventoy boot files, so qemu-test can also boot through Ventoy.
fetch-ventoy:
	$(DOCKER) scripts/fetch-ventoy.sh

build:
	$(OFFLINE) $(IMAGE) scripts/build.sh

# Boots the finished ISO in QEMU (BIOS, UEFI, through Ventoy) and drives it
# via the emulated keyboard. Pass T="bios uefi" to run selected scenarios.
qemu-test:
	$(OFFLINE) $(if $(wildcard /dev/kvm),--device /dev/kvm --group-add $(shell stat -c %g /dev/kvm)) \
	  $(IMAGE) python3 -I scripts/qemu-test.py $(T)

# Fast unit tests on the host Go toolchain (no Docker).
test:
	cd seedcheck && go vet ./... && go test -count=1 ./...

clean:
	rm -rf build out
