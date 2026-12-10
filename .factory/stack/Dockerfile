FROM <base>@sha256:<digest>
# The stack image of this repository: a starting text the factory proposed
# when the repository was onboarded, from the toolchains its files show. The
# factory has no base image and no default recipe, so this is no working
# image until you finish it:
#
#   - Replace the line above with the base image you choose: any glibc image
#     with apt-get, dnf or pacman, named by its digest, as in
#     debian:13@sha256:<64 hexadecimal characters>. The bake refuses a base
#     named by a tag alone.
#   - Choose the size of the stack's machines in the stack block of
#     .factory/repository.yaml: resources, with cpu and memory.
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
# The tree states no Go release: write the one to install as this ARG's value.
ARG GO_VERSION
ENV GOTOOLCHAIN=local
RUN cd /tmp \
  && curl -fsSLo go.tar.gz "https://dl.google.com/go/go${GO_VERSION}.linux-amd64.tar.gz" \
  && printf '%s  go.tar.gz\n' "$(curl -fsSL "https://dl.google.com/go/go${GO_VERSION}.linux-amd64.tar.gz.sha256")" | sha256sum -c - \
  && tar -C /usr/local --no-same-owner -xzf go.tar.gz \
  && rm go.tar.gz \
  && ln -s /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/ \
  && [ "$(go env GOVERSION)" = "go${GO_VERSION}" ]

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

USER 1000
