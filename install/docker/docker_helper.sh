#!/bin/sh
set -eu
case "$(arch)" in
    x86_64) v2raya_arch=x64 ;;
    armv7l) v2raya_arch=armv7 ;;
    aarch64) v2raya_arch=arm64 ;;
    riscv64) v2raya_arch=riscv64 ;;
    *)
        echo "Unsupported architecture: $(arch)" >&2
        exit 1
        ;;
esac

release=https://github.com/v2rayA/v2rayA/releases/download/vRealv2rayAVersion
mkdir -p build /usr/share/v2raya
for binary in v2raya v2raya_core; do
    wget -O "build/$binary" "$release/${binary}_linux_${v2raya_arch}_Realv2rayAVersion"
    test -s "build/$binary"
    install -m 0755 "build/$binary" "/usr/bin/$binary"
    rm "build/$binary"
done
/usr/bin/v2raya --version
/usr/bin/v2raya_core version

rules=https://raw.githubusercontent.com/mzz2017/dist-v2ray-rules-dat/master
for file in geosite.dat geoip.dat; do
    wget -O "/usr/share/v2raya/$file" "$rules/$file"
    test -s "/usr/share/v2raya/$file"
done
install -m 0644 /usr/share/v2raya/geosite.dat /usr/share/v2raya/LoyalsoldierSite.dat
apk add --no-cache iptables iptables-legacy nftables tzdata
install ./iptables.sh /usr/local/bin/iptables
install ./ip6tables.sh /usr/local/bin/ip6tables
install ./iptables.sh /usr/local/bin/iptables-nft
install ./ip6tables.sh /usr/local/bin/ip6tables-nft
install ./iptables.sh /usr/local/bin/iptables-legacy
install ./ip6tables.sh /usr/local/bin/ip6tables-legacy
