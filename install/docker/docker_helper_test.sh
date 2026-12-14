#!/bin/sh
# Exercise the image installer with local files only. Never install into /usr.
set -eu
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
sed 's|/usr/|./root/usr/|g; s/Realv2rayAVersion/1.2.3/g' docker_helper.sh > "$tmp/helper.sh"
cp iptables.sh ip6tables.sh "$tmp/"
cd "$tmp"
mkdir -p bin root/usr/bin root/usr/local/bin
export PATH="$tmp/bin:$PATH"
cat > bin/arch <<'EOF'
#!/bin/sh
echo "$ARCH"
EOF
printf '%s\n' '#!/bin/sh' 'exit 0' > bin/apk
cat > bin/wget <<'EOF'
#!/bin/sh
set -eu
test "$1" = -O
case "$2" in
    build/v2raya*)
        test "${3##*/}" = "${2##*/}_linux_x64_1.2.3"
        case "$FAULT:$2" in
            download:build/v2raya) exit 8 ;;
            empty:build/v2raya_core) : > "$2"; exit 0 ;;
            broken:build/v2raya_core) printf '#!/bin/sh\nexit 2\n' > "$2"; exit 0 ;;
        esac
        printf '#!/bin/sh\necho "$1" >> versions\n' > "$2" ;;
    *.dat) printf 'fixture\n' > "$2" ;;
    *) exit 3 ;;
esac
EOF
chmod +x bin/*
export ARCH=x86_64
for fault in download empty broken; do
    if FAULT=$fault sh ./helper.sh; then
        echo "installer accepted $fault" >&2
        exit 1
    fi
done
if ARCH=unknown FAULT=none sh ./helper.sh; then
    echo "installer accepted an unsupported architecture" >&2
    exit 1
fi
: > versions
FAULT=none sh ./helper.sh
test -x root/usr/bin/v2raya
test -x root/usr/bin/v2raya_core
test -s root/usr/share/v2raya/geoip.dat
cmp root/usr/share/v2raya/geosite.dat root/usr/share/v2raya/LoyalsoldierSite.dat
printf '%s\n' --version version | cmp - versions
