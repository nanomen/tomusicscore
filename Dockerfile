FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tomusicscore .

FROM python:3.12-slim AS verovio
RUN --mount=type=secret,id=build_ca \
    if [ -r /run/secrets/build_ca ]; then export PIP_CERT=/run/secrets/build_ca; fi && \
    python -m pip install --no-cache-dir --no-compile --only-binary=:all: --target=/out/verovio verovio==6.4.1

FROM ubuntu:24.04 AS recognizer
ARG TARGETARCH
RUN test "$TARGETARCH" = amd64
ADD --checksum=sha256:f20113aaa33b3149ec8d6a09b2a7963360e65fafd92d69389987a85bbc3ec7a3 https://github.com/Audiveris/audiveris/releases/download/5.11.0/Audiveris-5.11.0-ubuntu24.04-x86_64.deb /tmp/audiveris.deb
ADD --checksum=sha256:daa0c97d651c19fba3b25e81317cd697e9908c8208090c94c3905381c23fc047 https://raw.githubusercontent.com/tesseract-ocr/tessdata/4.1.0/eng.traineddata /tmp/eng.traineddata
RUN dpkg-deb -x /tmp/audiveris.deb /stage
ADD --checksum=sha256:681be2c2bead1bc7bd235df88c44e8e60ae73ae866840c0ad4e3b4c247bd37c2 https://raw.githubusercontent.com/tesseract-ocr/tessdata/4.1.0/rus.traineddata /tmp/rus.traineddata

FROM ubuntu:24.04 AS musicxml
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates curl poppler-utils fonts-dejavu-core \
    libasound2t64 libxext6 libxi6 libxrender1 libxtst6 libfontconfig1 libgomp1 && \
    rm -rf /var/lib/apt/lists/* && useradd --create-home --uid 10001 score && \
    install -d -m 700 -o score -g score /data && install -d -m 755 /opt/tessdata
COPY --from=recognizer /stage/opt/audiveris /opt/audiveris
COPY --from=recognizer --chmod=0444 /tmp/*.traineddata /opt/tessdata/
COPY --from=build /out/tomusicscore /usr/local/bin/
ENV OUTPUT_FORMAT=musicxml AUDIVERIS_BIN=/opt/audiveris/bin/Audiveris \
    OCR_LANGUAGES=eng+rus TESSDATA_PREFIX=/opt/tessdata GDK_SCALE=1 \
    _JAVA_OPTIONS="-Xms32m -Xmx768m -XX:ActiveProcessorCount=2 -XX:+UseSerialGC" \
    OMP_THREAD_LIMIT=2 DATA_DIR=/data LISTEN_ADDR=:3000
USER score
EXPOSE 3000
ENTRYPOINT ["/usr/local/bin/tomusicscore"]

FROM musicxml AS full
USER root
RUN apt-get update && apt-get install -y --no-install-recommends python3 && rm -rf /var/lib/apt/lists/*
COPY --from=verovio /out/verovio/ /usr/local/lib/python3.12/dist-packages/
ENV OUTPUT_FORMAT=full PYTHON_BIN=/usr/bin/python3 \
    _JAVA_OPTIONS="-Xms32m -Xmx2g -XX:ActiveProcessorCount=2"
USER score
