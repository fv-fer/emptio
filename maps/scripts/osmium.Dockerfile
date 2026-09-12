# Throwaway osmium-tool image for the maps pipeline (Stage A). There is no
# official osmium Docker image, so we bake the DISTRO package (Debian
# bookworm, osmium-tool 1.14.x, official build) into a local image once;
# `maps/scripts/build.sh` builds it on demand and reuses it afterwards.
FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends osmium-tool \
    && rm -rf /var/lib/apt/lists/*
ENTRYPOINT ["osmium"]
