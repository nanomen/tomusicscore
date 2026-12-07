FROM golang:1.26-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tomusicscore .

FROM python:3.12-slim AS verovio
RUN python -m pip install --no-cache-dir --no-compile --only-binary=:all: \
      --target=/out/verovio verovio==6.4.1

FROM ubuntu:24.04 AS engine
ARG DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl fonts-dejavu-core poppler-utils python3-pil && \
    curl -fsSL --retry 3 -o /tmp/audiveris.deb \
      https://github.com/Audiveris/audiveris/releases/download/5.11.0/Audiveris-5.11.0-ubuntu24.04-x86_64.deb && \
    echo 'f20113aaa33b3149ec8d6a09b2a7963360e65fafd92d69389987a85bbc3ec7a3  /tmp/audiveris.deb' | sha256sum -c - && \
    mkdir -p /usr/share/desktop-directories /usr/share/mime/packages && \
    apt-get install -y --no-install-recommends /tmp/audiveris.deb && \
    rm -rf /var/lib/apt/lists/* /tmp/audiveris.deb
# Audiveris uses the legacy OCR engine for score text.
RUN mkdir -p /opt/tessdata && curl -fsSL --retry 3 -o /opt/tessdata/eng.traineddata \
      https://raw.githubusercontent.com/tesseract-ocr/tessdata/4.1.0/eng.traineddata && \
    echo 'daa0c97d651c19fba3b25e81317cd697e9908c8208090c94c3905381c23fc047  /opt/tessdata/eng.traineddata' | sha256sum -c - && \
    curl -fsSL --retry 3 -o /opt/tessdata/rus.traineddata \
      https://raw.githubusercontent.com/tesseract-ocr/tessdata/4.1.0/rus.traineddata && \
    echo '681be2c2bead1bc7bd235df88c44e8e60ae73ae866840c0ad4e3b4c247bd37c2  /opt/tessdata/rus.traineddata' | sha256sum -c - && \
    sed -i 's/^java-options=-Xmx8G$/java-options=-Xmx2G/' /opt/audiveris/lib/app/Audiveris.cfg && \
    useradd --create-home --uid 10001 score && install -d -m 700 -o score -g score /data
ENV AUDIVERIS_BIN=/opt/audiveris/bin/Audiveris \
    PYTHON_BIN=/usr/bin/python3 \
    OCR_LANGUAGES=eng+rus \
    TESSDATA_PREFIX=/opt/tessdata \
    JAVA_TOOL_OPTIONS="-Djava.awt.headless=true -Dsun.java2d.uiScale=1 -XX:ActiveProcessorCount=2" \
    DATA_DIR=/data LISTEN_ADDR=:3000

FROM engine
COPY --from=verovio /out/verovio/ /usr/local/lib/python3.12/dist-packages/
COPY --from=build /out/tomusicscore /usr/local/bin/
USER score
EXPOSE 3000
ENTRYPOINT ["/usr/local/bin/tomusicscore"]
