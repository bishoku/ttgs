FROM node:22-bookworm-slim AS ui
WORKDIR /build
COPY ui/package*.json ./
RUN npm ci --no-audit --no-fund
COPY ui ./
RUN npm run build
WORKDIR /build/visuals
RUN npm install --no-audit --no-fund && npm run build

FROM golang:1.25-bookworm AS go
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /out/ttgs ./cmd/ttgs && CGO_ENABLED=0 go build -trimpath -o /out/mocktempo ./cmd/mocktempo

FROM scratch AS mock
COPY --from=go /out/mocktempo /mocktempo
USER 65532
ENTRYPOINT ["/mocktempo"]

FROM python:3.12-slim-bookworm AS app
RUN pip install --no-cache-dir 'duckdb==1.4.3' 'psycopg[binary]==3.2.10' && mkdir /data && chown 65532 /data
COPY --from=go /out/ttgs /usr/local/bin/
COPY --from=ui /build/dist /opt/ttgs/ui
COPY deploy/export.py /opt/ttgs/export.py
COPY deploy/admin.py /opt/ttgs/admin.py
ENV UI_DIR=/opt/ttgs/ui DATA_DIR=/data ANALYTICS_SCRIPT=/opt/ttgs/export.py
USER 65532
EXPOSE 8080
ENTRYPOINT ["ttgs"]
