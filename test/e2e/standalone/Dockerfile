# Operator-built qualification image, never a production runtime entrypoint.
ARG CODEX_BASE=thinkpixel-codex:development
FROM ${CODEX_BASE}
COPY --chmod=0755 agentd.test /probe/agentd.test
COPY --chmod=0755 thinkpixel-resume-probe /usr/local/bin/thinkpixel-resume-probe
COPY config.example.json /probe/deploy/agentd/config.example.json
WORKDIR /probe/internal/app/agentd
USER 65532:65532
ENTRYPOINT ["/bin/sleep", "1800"]
