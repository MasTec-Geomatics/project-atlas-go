#!/bin/sh
# Disposable local PKI only. The CA keys and requests never leave tmpfs.
set -eu
umask 077
cd /run/issuance

authority() {
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 365 \
        -subj "/CN=Atlas local $1" -addext basicConstraints=critical,CA:TRUE \
        -keyout ca.key -out ca.crt
}

issue() {
    openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
        -subj "/CN=$1" -keyout "/$1/tls.key" -out request
    printf 'basicConstraints=critical,CA:FALSE\nextendedKeyUsage=%s\nsubjectAltName=%s\n' "$2" "$3" >extensions
    openssl x509 -req -in request -CA ca.crt -CAkey ca.key -days 365 \
        -extfile extensions -out "/$1/tls.crt"
    chown "$4" "/$1/tls.key"
    install -m 644 ca.crt "/$1/ca.crt"
    chmod 644 "/$1/tls.crt"
}

# Preserve the trust roots across restarts. Issue all peers together.
if [ ! -f /db/ca.crt ]; then
    authority postgres
    issue postgis serverAuth DNS:postgis,IP:127.0.0.1 postgres
    authority handoff
    issue api clientAuth DNS:api 65532
    issue api-https serverAuth DNS:localhost,DNS:api,IP:127.0.0.1 65532
    issue iam-worker serverAuth DNS:iam-worker 65532
    install -m 644 /postgis/ca.crt /db/ca.crt
fi

openssl verify -purpose sslserver -verify_hostname postgis -CAfile /db/ca.crt /postgis/tls.crt
openssl verify -purpose sslclient -verify_hostname api -CAfile /iam-worker/ca.crt /api/tls.crt
openssl verify -purpose sslserver -verify_hostname iam-worker -CAfile /api/ca.crt /iam-worker/tls.crt
openssl verify -purpose sslserver -verify_hostname localhost -CAfile /api/ca.crt /api-https/tls.crt
