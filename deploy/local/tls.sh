#!/bin/sh
# Disposable local PKI only. The CA keys and requests never leave tmpfs.
set -eu
umask 077
cd /run/issuance

# Keep existing database certificates stable across restarts.
if [ ! -f /db/ca.crt ]; then
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 365 \
        -subj "/CN=Atlas local postgres" -addext basicConstraints=critical,CA:TRUE \
        -keyout ca.key -out ca.crt
    openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
        -subj "/CN=postgis" -keyout /postgis/tls.key -out request
    printf '%s\n' basicConstraints=critical,CA:FALSE extendedKeyUsage=serverAuth \
        subjectAltName=DNS:postgis,IP:127.0.0.1 >extensions
    openssl x509 -req -in request -CA ca.crt -CAkey ca.key -days 365 \
        -extfile extensions -out /postgis/tls.crt
    chown postgres /postgis/tls.key
    chmod 644 /postgis/tls.crt
    install -m 644 ca.crt /postgis/ca.crt
    install -m 644 ca.crt /db/ca.crt
fi

openssl verify -purpose sslserver -verify_hostname postgis -CAfile /db/ca.crt /postgis/tls.crt
