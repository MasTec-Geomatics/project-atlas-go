FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

ARG DEV_USER=developer
ARG USER_UID=1000
ARG USER_GID=1000
ARG MISE_VERSION=2026.12.8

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

SHELL ["/bin/bash", "-o", "pipefail", "-c"]
RUN case "$(dpkg --print-architecture)" in \
        amd64) arch=x64; digest=c2857f0ac537563ddd883127d8f7f8278d9cce7bf3705559eb4bf19ff7116b1d ;; \
        arm64) arch=arm64; digest=75b611916d658173af128abce62c8b9ed1614e1e902d65b036098db0366f6b8b ;; \
        *) exit 1 ;; \
    esac \
    && curl -fsSL "https://github.com/jdx/mise/releases/download/v${MISE_VERSION}/mise-v${MISE_VERSION}-linux-${arch}" -o /tmp/mise \
    && echo "$digest  /tmp/mise" | sha256sum -c - \
    && install -Dm755 /tmp/mise "$HOME/.local/bin/mise" \
    && rm /tmp/mise

WORKDIR /workspace
ENV MISE_TRUSTED_CONFIG_PATHS=/workspace
ENV MISE_OVERRIDE_CONFIG_FILENAMES=mise.toml GIT_NO_REPLACE_OBJECTS=1
COPY --chown=${USER_UID}:${USER_GID} mise.toml ./

# Bootstrap Socket before installing agent CLIs.
RUN mise use --global node@26.15.0 just@1.59.0 \
    && mise install \
    && mise exec -- sfw npm install --global --prefix "$HOME/.local" \
        @openai/codex@0.177.4 @anthropic-ai/claude-code@2.1.346 \
    && mise reshim

# Authenticate the bootstrap before it verifies the signed CLI release.
RUN curl -fsSL https://cli.coderabbit.ai/releases/0.9.9/install.sh -o /tmp/cr-install \
    && echo "84e1658cdcf5ec517a4f1ce4d752dea6a01981f33c6f015df8fda4ea641f1046  /tmp/cr-install" | sha256sum -c - \
    && CODERABBIT_VERSION=0.9.9 sh /tmp/cr-install </dev/null \
    && rm /tmp/cr-install \
    && coderabbit --version

# Login shells reset PATH on Debian.
RUN echo "export PATH=\"\$HOME/.local/share/mise/shims:\$PATH\"" >> "$HOME/.profile"
CMD ["sleep", "infinity"]
