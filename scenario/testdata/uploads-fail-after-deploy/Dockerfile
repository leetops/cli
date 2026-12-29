FROM python:3.13-slim
RUN useradd --system app && mkdir -p /srv/uploads && chown app:app /srv/uploads
COPY app.py /srv/app.py
COPY break.sh /tmp/break.sh
RUN sh /tmp/break.sh && rm /tmp/break.sh
EXPOSE 8080
CMD ["setpriv", "--reuid=app", "--regid=app", "--clear-groups", "python", "/srv/app.py"]
