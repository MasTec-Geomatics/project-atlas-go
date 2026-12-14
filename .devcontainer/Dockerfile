FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

ARG DEV_USER=developer
ARG USER_UID=1000
ARG USER_GID=1000
ARG MISE_VERSION=2026.12.7

ENV DEBIAN_FRONTEND=noninteractive

# Use security updates from Debian stable. Exact apt revisions rotate out of the archive.
# hadolint ignore=DL3008
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        bash \
        build-essential \
        ca-certificates \
        curl \
        gdal-bin \
        git \
        jq \
        openssh-client \
        pkg-config \
        ripgrep \
        unzip \
        xz-utils \
    && rm -rf /var/lib/apt/lists/*

# Create an unprivileged development user.
RUN groupadd --non-unique --gid "${USER_GID}" "${DEV_USER}" \
    && useradd \
        --uid "${USER_UID}" \
        --gid "${USER_GID}" \
        --create-home \
        --shell /bin/bash \
        "${DEV_USER}"

# Docker copies directory ownership into new, empty authentication volumes.
RUN install -d -o "$DEV_USER" -g "$DEV_USER" /workspace /claude-state \
    /home/$DEV_USER/.codex /home/$DEV_USER/.coderabbit

USER ${DEV_USER}
ENV HOME=/home/${DEV_USER}
ENV PATH="${HOME}/.local/bin:${HOME}/.local/share/mise/shims:${PATH}"

RUN curl -fsSL https://mise.run -o /tmp/mise-install \
    && MISE_VERSION="${MISE_VERSION}" sh /tmp/mise-install \
    && rm /tmp/mise-install

# Bootstrap Socket before installing agent CLIs.
RUN mise use --global node@24.23.0 just@1.59.0 npm:sfw@2.0.6 \
    && mise exec -- sfw npm install --global --prefix "$HOME/.local" \
        @openai/codex@0.177.4 @anthropic-ai/claude-code@2.1.346 \
    && mise reshim

RUN curl -fsSL https://cli.coderabbit.ai/install.sh -o /tmp/cr-install \
    && CODERABBIT_VERSION=0.9.9 sh /tmp/cr-install </dev/null \
    && rm /tmp/cr-install \
    && coderabbit --version

WORKDIR /workspace
ENV MISE_TRUSTED_CONFIG_PATHS=/workspace
ENV MISE_OVERRIDE_CONFIG_FILENAMES=mise.toml GIT_NO_REPLACE_OBJECTS=1
COPY --chown=${USER_UID}:${USER_GID} mise.toml ./
# Login shells reset PATH on Debian.
RUN mise install \
    && echo "export PATH=\"\$HOME/.local/share/mise/shims:\$PATH\"" >> "$HOME/.profile"
CMD ["sleep", "infinity"]
