FROM debian:stable-slim
RUN echo ready > /srv/report.txt
COPY break.sh /tmp/break.sh
RUN sh /tmp/break.sh && rm /tmp/break.sh
CMD ["sleep", "infinity"]
