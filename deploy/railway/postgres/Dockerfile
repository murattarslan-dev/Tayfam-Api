FROM postgres:18.6-trixie
RUN apt-get update && apt-get install -y --no-install-recommends openssl && rm -rf /var/lib/apt/lists/*
COPY deploy/railway/postgres/init.sh /docker-entrypoint-initdb.d/10-tayfam.sh
COPY deploy/railway/postgres/entrypoint.sh /usr/local/bin/tayfam-entrypoint.sh
ENV POSTGRES_INITDB_ARGS="--locale-provider=icu --icu-locale=tr-TR --locale=C.UTF-8 --data-checksums"
# Birimin kökünde lost+found olabilir; veri alt dizindedir.
ENV PGDATA=/var/lib/postgresql/veri/pgdata
ENTRYPOINT ["tayfam-entrypoint.sh"]
