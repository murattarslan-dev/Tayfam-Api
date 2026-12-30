#!/bin/bash
# TLS sertifikası her açılışta yeniden üretilir; istemciler sslmode=require
# kullanır (şifreleme var, sertifika doğrulaması yok; cluster'daki gibi).
set -euo pipefail
install -d -m 700 -o postgres -g postgres /tls
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 \
  -subj /CN=tayfam-pg -keyout /tls/key.pem -out /tls/cert.pem 2> /dev/null
chown postgres:postgres /tls/key.pem /tls/cert.pem
chmod 600 /tls/key.pem
exec docker-entrypoint.sh postgres \
  -c ssl=on -c ssl_cert_file=/tls/cert.pem -c ssl_key_file=/tls/key.pem \
  -c password_encryption=scram-sha-256 -c max_connections=60 \
  -c shared_buffers=64MB -c effective_cache_size=192MB -c work_mem=4MB -c maintenance_work_mem=32MB \
  -c max_wal_size=256MB -c jit=off \
  -c log_statement=none -c log_min_duration_statement=-1 -c log_min_error_statement=panic
