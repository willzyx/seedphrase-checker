# Build + test environment. Nothing from this image ends up in the ISO except
# GRUB (boot loader files) and the outputs of gcc/go.
ARG DEBIAN_IMAGE
FROM ${DEBIAN_IMAGE}

ARG DEBIAN_SNAPSHOT
RUN rm -f /etc/apt/sources.list.d/* && \
    printf '%s\n' \
      "deb [check-valid-until=no] http://snapshot.debian.org/archive/debian/${DEBIAN_SNAPSHOT} trixie main" \
      "deb [check-valid-until=no] http://snapshot.debian.org/archive/debian/${DEBIAN_SNAPSHOT} trixie-updates main" \
      "deb [check-valid-until=no] http://snapshot.debian.org/archive/debian-security/${DEBIAN_SNAPSHOT} trixie-security main" \
      > /etc/apt/sources.list && \
    apt-get -o Acquire::Retries=5 update && \
    DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::Retries=5 install -y --no-install-recommends \
      build-essential flex bison bc libelf-dev libssl-dev xz-utils cpio kmod \
      xorriso mtools faketime grub-common grub-pc-bin grub-efi-amd64-bin \
      qemu-system-x86 ovmf \
      ca-certificates curl gnupg dirmngr python3 && \
    rm -rf /var/lib/apt/lists/*

ARG GO_VERSION
ARG GO_SHA256
RUN curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" -o /tmp/go.tgz && \
    echo "${GO_SHA256}  /tmp/go.tgz" | sha256sum -c - && \
    tar -C /usr/local -xzf /tmp/go.tgz && rm /tmp/go.tgz

ENV PATH=/usr/local/go/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    HOME=/tmp/home GOCACHE=/tmp/home/gocache GOFLAGS=-mod=mod GOTOOLCHAIN=local \
    LC_ALL=C TZ=UTC
RUN mkdir -p /tmp/home && chmod 1777 /tmp/home
WORKDIR /src
