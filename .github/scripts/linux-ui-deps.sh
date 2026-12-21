#!/bin/sh
# What the root package's ui.Tester tests need on Linux: MyGo sets and draws
# text with Pango and cairo, loaded at run time, and the layouts they check
# assume fonts about as wide as SF and Segoe UI, which Noto Sans is and
# DejaVu Sans, the usual fallback, is not.
set -eu
sudo=''; [ "$(id -u)" = 0 ] || sudo=sudo
$sudo apt-get update -qq
$sudo apt-get install -y -qq --no-install-recommends libpango-1.0-0 libpangocairo-1.0-0 libpangoft2-1.0-0 fonts-noto-core fonts-noto-cjk >/dev/null
$sudo tee /etc/fonts/local.conf >/dev/null <<'XML'
<?xml version="1.0"?>
<!DOCTYPE fontconfig SYSTEM "fonts.dtd">
<fontconfig>
  <alias binding="strong"><family>sans-serif</family><prefer><family>Noto Sans</family><family>Noto Sans CJK SC</family></prefer></alias>
  <alias binding="strong"><family>system-ui</family><prefer><family>Noto Sans</family><family>Noto Sans CJK SC</family></prefer></alias>
</fontconfig>
XML
$sudo fc-cache -f >/dev/null
