FROM debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
# The stack image of this repository: Debian 13 slim with git and Go. The
# base is named by the digest of its image index, from which a linux amd64
# build takes the amd64 image; the bake refuses a base named by a tag alone.
# The size of the stack's machines is stack.resources in
# .factory/repository.yaml.
#
# Every stack image ends as uid 1000 over an empty home, with a shell and
# git 2.38 or newer, and holds no credential. The factory's own runtime
# arrives in each pod when it starts and is never part of the image. The
# probe beside this file is the repository's own check of a new image: the
# bake runs it before it serves the image.
# The downloads below are for linux amd64.

# git, and what the downloads below need, from the base's own packages.
RUN if command -v apt-get >/dev/null; then \
      apt-get update \
      && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends git ca-certificates curl gzip tar \
      && rm -rf /var/lib/apt/lists/*; \
    elif command -v dnf >/dev/null; then \
      dnf install -y --allowerasing git ca-certificates curl gzip tar \
      && dnf clean all; \
    elif command -v pacman >/dev/null; then \
      pacman -Syu --noconfirm --needed git ca-certificates curl gzip tar \
      && rm -rf /var/cache/pacman/pkg/*; \
    else \
      echo 'the base has none of apt-get, dnf and pacman: install git ca-certificates curl gzip tar with its own package manager' >&2; \
      exit 1; \
    fi \
  && git --version \
  && git_release="$(git --version | cut -d ' ' -f 3)" \
  && git_minor="${git_release#*.}" \
  && if ! { [ "${git_release%%.*}" -gt 2 ] || { [ "${git_release%%.*}" -eq 2 ] && [ "${git_minor%%.*}" -ge 38 ]; }; }; then \
       echo "git ${git_release} is older than 2.38, the oldest git a stack image may carry" >&2; \
       exit 1; \
     fi

# Go, at the release the go.mod and go.work files state, from go.dev,
# checked against the SHA-256 go.dev publishes beside it. GOTOOLCHAIN=local
# holds the go command to this release: a machine fetches no other
# toolchain.
# go.mod states go 1.27 and no toolchain line: GO_VERSION is a Go 1.27
# release.
# Go lives in /usr/lib/go, where a distribution's own Go package puts it,
# and not in /usr/local/go. The factory's secret scan of the image skips
# usr/lib but reads usr/local, and the Go tree carries its standard
# library's test fixtures: private keys in PEM form under crypto/tls and
# crypto/x509, and token-shaped lines in tests. In /usr/local/go the scan
# refused the image for them. The go command finds its GOROOT through the
# link in /usr/local/bin.
ARG GO_VERSION=1.27.5
ENV GOTOOLCHAIN=local
RUN cd /tmp \
  && curl -fsSLo go.tar.gz "https://dl.google.com/go/go${GO_VERSION}.linux-amd64.tar.gz" \
  && printf '%s  go.tar.gz\n' "$(curl -fsSL "https://dl.google.com/go/go${GO_VERSION}.linux-amd64.tar.gz.sha256")" | sha256sum -c - \
  && tar -C /usr/lib --no-same-owner -xzf go.tar.gz \
  && rm go.tar.gz \
  && ln -s /usr/lib/go/bin/go /usr/lib/go/bin/gofmt /usr/local/bin/ \
  && [ "$(go env GOVERSION)" = "go${GO_VERSION}" ] \
  && [ "$(go env GOROOT)" = /usr/lib/go ]

# The stack's user: uid 1000 over an empty home. A base that already has a
# user of uid 1000 (ubuntu's own, from 23.04 on) keeps that user and gives
# it the empty home; any other base gets the user dev. The tools above live
# outside the home, so each answers under an empty HOME.
RUN if getent passwd 1000 >/dev/null; then \
      usermod --home /home/dev --shell /bin/sh "$(getent passwd 1000 | cut -d : -f 1)"; \
    else \
      useradd --uid 1000 --user-group --shell /bin/sh --home-dir /home/dev --no-create-home dev; \
    fi \
  && install -d -o 1000 -g "$(getent passwd 1000 | cut -d : -f 4)" -m 0755 /home/dev

# /var/run as a relative link. Debian's is the absolute /var/run -> /run,
# and the factory's step runner opened its visit token under /var/run
# through Go's os.Root, which refuses an absolute link: every sandbox step
# then waited, silent, until its deadline. A relative link reads the same
# everywhere.
RUN if [ "$(readlink /var/run)" = /run ]; then ln -sfn ../run /var/run; fi \
  && [ -d /var/run/ ]

USER 1000
