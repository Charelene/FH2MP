# The one test environment, used by GitHub (.github/workflows/ci.yml) and on a developer machine (release/ci.sh --container), so a
# check that passes in one passes in the other. Debian's Wine and mingw-w64 for the shim checks, PostgreSQL 16 as on the servers and
# ImageMagick as on them (the Go tests), Go of native/go.mod. The base is plain Debian bookworm-slim, pinned by the digest the Docker Hub
# registry gives that tag (read 2026-12-01; the dated tag names the same digest). It was Python's image, which is that Debian plus Python, until
# no shim check needed Python any more; what the Python image set up besides stays: LANG=C.UTF-8 and the packages ca-certificates, netbase and
# tzdata. Bump the base image or a package on purpose.
FROM docker.io/library/debian:bookworm-20261123-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e

ENV LANG=C.UTF-8
ARG PGDG_FINGERPRINT=B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8
RUN set -eux; \
    apt-get -o Acquire::Retries=3 update; \
    apt-get install -y --no-install-recommends ca-certificates netbase tzdata curl gnupg; \
    curl -fsSL https://www.postgresql.org/media/keys/ACCC4CF8.asc -o /tmp/pgdg.asc; \
    gpg --batch --show-keys --with-colons /tmp/pgdg.asc | grep -q "^fpr:::::::::${PGDG_FINGERPRINT}:"; \
    gpg --batch --dearmor -o /usr/share/keyrings/pgdg.gpg /tmp/pgdg.asc; \
    echo "deb [signed-by=/usr/share/keyrings/pgdg.gpg] https://apt.postgresql.org/pub/repos/apt bookworm-pgdg main" > /etc/apt/sources.list.d/pgdg.list; \
    apt-get -o Acquire::Retries=3 update; \
    apt-get install -y --no-install-recommends \
        postgresql-16 \
        git rsync gcc libc6-dev wine wine64 gcc-mingw-w64-x86-64 imagemagick; \
    rm -rf /var/lib/apt/lists/* /tmp/pgdg.asc

# Go for the port in native/ (release/ci.sh go): the version of native/go.mod, checked against the hash go.dev publishes for the tarball.
ARG GO_VERSION=1.27.3
ARG GO_SHA256=65efbc80fdc1fa2cd2631cad5b481777a68e8725f34e89f50fc6ac714e379b40
RUN set -eux;     curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" -o /tmp/go.tgz;     echo "${GO_SHA256}  /tmp/go.tgz" | sha256sum -c -;     tar -C /usr/local -xzf /tmp/go.tgz;     rm /tmp/go.tgz

# PostgreSQL refuses to run as root; the checks run as this user.
RUN useradd --create-home --uid 1000 ci
USER ci
ENV PATH=/usr/local/go/bin:/usr/lib/postgresql/16/bin:$PATH
WORKDIR /src
