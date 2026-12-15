#!/bin/sh
# Design yardr-vdxa, 2.3. Run as root inside a throwaway container, with this
# directory at $KIT (default /tmp/kit). It makes a certificate authority that
# only this container trusts, points the two Google hosts gws calls at
# 127.0.0.1, and starts standin-google.js there. Nothing outside the container
# changes. It needs openssl, and installs it with apt where it is missing.
set -eu
KIT=${KIT:-/tmp/kit}
command -v openssl >/dev/null 2>&1 || { apt-get update -qq >/dev/null 2>&1; apt-get install -y -qq openssl >/dev/null 2>&1; }
W=/opt/standin
mkdir -p "$W"
cd "$W"
openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.crt -days 2 -subj "/CN=standin-ca" 2>/dev/null
openssl req -newkey rsa:2048 -nodes -keyout srv.key -out srv.csr -subj "/CN=oauth2.googleapis.com" 2>/dev/null
printf 'subjectAltName=DNS:oauth2.googleapis.com,DNS:www.googleapis.com,DNS:accounts.google.com\n' > san.ext
openssl x509 -req -in srv.csr -CA ca.crt -CAkey ca.key -CAcreateserial -out srv.crt -days 2 -extfile san.ext 2>/dev/null
cp ca.crt /usr/local/share/ca-certificates/standin-ca.crt
update-ca-certificates >/dev/null 2>&1
grep -q 'oauth2.googleapis.com' /etc/hosts || printf '127.0.0.1 oauth2.googleapis.com www.googleapis.com\n' >> /etc/hosts
chmod 644 "$W"/*.crt "$W"/srv.key
nohup node "$KIT/standin-google.js" >/tmp/standin.log 2>&1 &
i=0
while [ $i -lt 20 ] && ! grep -q listening /tmp/standin.log 2>/dev/null; do i=$((i+1)); sleep 0.25; done
cat /tmp/standin.log
