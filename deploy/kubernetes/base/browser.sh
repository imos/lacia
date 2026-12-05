#!/bin/sh
# The browser container: Chromium on an Xpra screen, which the web page
# "ブラウザー" shows through lacia serve (browser-screen in lacia.conf). The
# owner signs in to sites there; the login stays in /browser/profile, a
# volume of its own. Xpra and Chromium's debugging port listen on 127.0.0.1
# only, so nothing outside the Pod reaches them.
#
# Chromium runs without its sandbox, which needs user namespaces a Pod does
# not usually have. It shares the Pod's network with the server, so a page
# that took Chromium over could call the server's API on 127.0.0.1.
set -eu
export HOME=/browser/home XDG_RUNTIME_DIR=/browser/run
mkdir -p "$HOME" "$XDG_RUNTIME_DIR" /browser/profile
# A Chromium stopped with the Pod leaves its lock behind, and the next one
# would refuse the profile.
rm -f /browser/profile/SingletonLock /browser/profile/SingletonSocket /browser/profile/SingletonCookie
chrome='/usr/bin/chromium --no-sandbox --user-data-dir=/browser/profile --no-first-run --no-default-browser-check --disable-dev-shm-usage --remote-debugging-address=127.0.0.1 --remote-debugging-port=9222 --restore-last-session --lang=ja'
# Chromium closed from the screen comes back after a moment.
exec xpra start :100 --daemon=no --bind-tcp=127.0.0.1:14500 --html=on \
  --mdns=no --pulseaudio=no --notifications=no --webcam=no --printing=no \
  --systemd-run=no --dbus=no --exit-with-children=no \
  --start-child="sh -c 'while :; do $chrome; sleep 2; done'"
