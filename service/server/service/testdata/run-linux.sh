#!/usr/bin/env bash
# Run the opt-in proxy tests in private mount, PID and network namespaces.
# Supply V2RAYA_TEST_CORE and XRAY_LOCATION_ASSET. Set V2RAYA_NETNS_TEST_TINYTUN
# for the optional tun case. Pass one or more mode names to run a subset.
set -euo pipefail
umask 077
root=$(cd "$(dirname "$0")/../../../.." && pwd)
core=${V2RAYA_TEST_CORE:?path to the merged v2raya_core binary}
assets=${XRAY_LOCATION_ASSET:?directory containing geoip.dat and geosite.dat}
count=${V2RAYA_TEST_COUNT:-1}
[[ $count =~ ^[1-9][0-9]*$ && -x $core && -s $assets/geosite.dat && -s $assets/geoip.dat ]] || {
    echo "Check the test count, core executable and resource files." >&2
    exit 2
}
work=$(mktemp -d /tmp/v2raya-linux.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off
if (($# == 0)); then
    set -- kernel base {full,resolver}-{redirect,tproxy} {redirect,tproxy}{,6,6shared} \
        system_proxy lite off lan-{nft,xt,legacy}-{redirect,tproxy}
    if [[ -n ${V2RAYA_NETNS_TEST_TINYTUN:-} ]]; then
        set -- "$@" tun
    else
        echo "SKIP tun (set V2RAYA_NETNS_TEST_TINYTUN to include it)"
    fi
fi
# Repeat with a fresh database, resolver directory and namespaces each time.
modes=("$@")
for ((i=1; i<count; i++)); do set -- "$@" "${modes[@]}"; done
for mode in "$@"; do
    pkg=server/service
    pattern='^TestTransparentSniffingWithCore$'
    case "$mode" in
        kernel)
            pkg=kernel/v2ray
            pattern='^Test(.*WithRealCore|.*WithMainCore|DNSStartupWaitsForListener|SavedSelectionWithUnavailableNode|PreflightDetectsChangedDependencies|RecoveryProbeCannotResumeStoppedGeneration)$' ;;
        base) pattern='^Test(.*WithRealCore|RoutingRulesWithMainCore|SettingReloadWithMainCore|IndependentLatencyCore|(Subscription(Recovery|Publication|Transport)|ScheduledRound)WithMainCore)$' ;;
        full-redirect|full-tproxy)
            pattern='^Test(SettingReloadWithMainCore|RoutingRulesWithMainCore|IndependentLatencyCore)$' ;;
        resolver-redirect|resolver-tproxy) pattern='^TestResolverPolicyWithMainCore$' ;;
        lan-nft-redirect|lan-nft-tproxy|lan-xt-redirect|lan-xt-tproxy|lan-legacy-redirect|lan-legacy-tproxy) pattern='^TestResolverPolicyWithMainCore$' ;;
        tproxy)
            pattern='^TestTransparent(Sniffing|QUIC)WithCore$'
            if [[ ! -x $work/initial ]]; then
                (cd "$root/core" && go build -mod=readonly -o "$work/initial" ../service/server/service/testdata/quic_initial.go)
            fi ;;
        tun) test -x "${V2RAYA_NETNS_TEST_TINYTUN:?path to the TinyTun executable}" ;;
        redirect|redirect6|redirect6shared|tproxy6|tproxy6shared|off|lite|system_proxy) ;;
        *) echo "Unknown test mode: $mode" >&2; exit 2 ;;
    esac
    testbin="$work/${pkg##*/}.test"
    if [[ ! -x $testbin ]]; then
        (cd "$root/service" && go test -mod=readonly -tags with_gvisor,tinytun -race -c -o "$testbin" "./$pkg")
    fi
    echo "=== $mode"
    tmp=$(mktemp -d "$work/case.XXXXXXXX")
    mkdir -p "$tmp"/{etc,home,bin,config,assets}
    cp -L "$core" "$tmp/bin/v2raya_core"
    cp -L "$assets"/{geoip,geosite}.dat "$tmp/assets/"
    if [[ $mode == tun ]]; then cp -L "$V2RAYA_NETNS_TEST_TINYTUN" "$tmp/bin/tinytun"; fi
    cp -L /etc/{services,protocols} "$tmp/etc/"
    printf 'hosts: files dns\n' > "$tmp/etc/nsswitch.conf"
    printf '127.0.0.1 localhost\n::1 localhost\n' > "$tmp/etc/hosts"
    printf 'nameserver 127.0.0.1\n' > "$tmp/etc/resolv.conf"
    # Setup and the test execute in the same unshare call. Any setup failure
    # is fatal. No firewall command runs in the calling network namespace.
    # The inner mount namespace is distinct even from the sandbox PID 1.
    # shellcheck disable=SC2016 # Pass the argument vector through sandbox PID 1.
    env -i PATH="$tmp/bin:/usr/sbin:/usr/bin:/sbin:/bin" GOMAXPROCS=4 LANG=C.UTF-8 \
        HOME="$tmp/home" V2RAYA_CONFIG="$tmp/config" V2RAYA_TEST_PRIVATE_ETC="$tmp/etc" \
        V2RAYA_TEST_CORE="$tmp/bin/v2raya_core" V2RAYA_NETNS_TEST_CORE="$tmp/bin/v2raya_core" \
        XRAY_LOCATION_ASSET="$tmp/assets" V2RAYA_TEST_GEOSITE="$tmp/assets/geosite.dat" \
        unshare -mnpf --mount-proc --kill-child --propagation private \
        bash -c 'unshare -m --propagation private "$@"; exit $?' init \
        bash -seu -o pipefail -- "$mode" "$tmp" "$root/service/$pkg" "$testbin" \
        "$pattern" > "$tmp/result" 2>&1 <<'PRIVATE' || { cat "$tmp/result" >&2; exit 1; }
mode=$1
umask 022
tmp=$2
cd "$3" || exit
mount --bind "$tmp/etc" /etc
mount -t tmpfs tmpfs /run
test /etc/resolv.conf -ef "$tmp/etc/resolv.conf"
ip link set lo up
case "$mode" in
    kernel|base) ;;
    full-*|resolver-*)
        export V2RAYA_TEST_RESOLVER_FAULTS=1 V2RAYA_NETNS_TEST_MODE=${mode#*-}
        ip link add lab0 type dummy
        ip addr add 192.0.2.3/24 dev lab0
        ip link set lab0 up ;;
    lan-*)
        backend=${mode#lan-}
        export V2RAYA_NETNS_TEST_MODE=${backend#*-} V2RAYA_IPV6_SUPPORT=on
        export V2RAYA_NFTABLES_SUPPORT=off
        xt=nft
        case "${backend%%-*}" in
            nft) export V2RAYA_NFTABLES_SUPPORT=on ;;
            legacy) xt=legacy ;;
        esac
        for name in iptables ip6tables; do
            ln -s "$(command -v "$name-$xt")" "$tmp/bin/$name"
        done
        # shellcheck disable=SC2016 # $1 belongs to the child.
        unshare -n bash -ec 'ip link set lo up; touch "$1/ready"; exec sleep infinity' peer "$tmp" &
        peer=$!
        trap 'kill "$peer" 2>/dev/null || true; wait "$peer" || true' EXIT
        export V2RAYA_TEST_DNS_PEER=$peer
        for _ in {1..80}; do if [[ -f $tmp/ready ]]; then break; fi; sleep 0.05; done
        test -f "$tmp/ready"
        ip link add lan806 type veth peer name other806 netns "$peer"
        ip addr add 198.51.100.1/24 dev lan806
        ip -6 addr add 2001:db8:806::1/64 dev lan806 nodad
        ip link set lan806 up
        nsenter -t "$peer" -n ip addr add 198.51.100.2/24 dev other806
        nsenter -t "$peer" -n ip -6 addr add 2001:db8:806::2/64 dev other806 nodad
        nsenter -t "$peer" -n ip link set other806 up ;;
    tun)
        export V2RAYA_NETNS_TEST_MODE=tun V2RAYA_TEST_REDIRECT=1 V2RAYA_NETNS_TEST_TINYTUN="$tmp/bin/tinytun"
        ip link add lab0 type dummy
        ip addr add 172.28.97.1/24 dev lab0
        ip link set lab0 up
        ip route add default via 172.28.97.2 dev lab0
        ip -6 addr add 2001:db8:5::1/64 dev lab0 nodad
        ip -6 route add default via 2001:db8:5::2 dev lab0 ;;
    off|lite|system_proxy) export V2RAYA_NETNS_TEST_MODE=$mode V2RAYA_TEST_REDIRECT=1 ;;
    tproxy*|redirect*)
        export V2RAYA_NETNS_TEST_MODE=${mode%6*} V2RAYA_TEST_REDIRECT=1
        family=ip
        target=192.0.2.150
        listener=127.0.0.1
        if [[ $mode == *6* ]]; then
            family=ip6
            target=2001:db8:5::150
            listener='[::1]'
            export V2RAYA_TEST_IPV6=1
            if [[ $mode == *shared ]]; then export V2RAYA_TEST_SHARING=1; fi
        fi
        ip route add local "$target" dev lo
        nft add table "$family" test806
        if [[ $mode == tproxy* ]]; then
            nft "add chain $family test806 prerouting { type filter hook prerouting priority mangle; policy accept; }"
            nft "add rule $family test806 prerouting $family daddr $target tcp dport 18080 tproxy to $listener:52345 accept"
            if [[ $mode == tproxy ]]; then
                nft "add rule ip test806 prerouting ip daddr $target udp dport 18080 tproxy to $listener:52345 accept"
                export V2RAYA_TEST_QUIC_INITIAL="$tmp/packet"
                "$tmp/../initial" > "$tmp/packet"
            fi
        else
            nft "add chain $family test806 output { type nat hook output priority dstnat; policy accept; }"
            nft "add rule $family test806 output $family daddr $target tcp dport 18080 redirect to :52345"
        fi ;;
esac
"$4" -test.run="$5" -test.count=1 -test.timeout=240s -test.v
PRIVATE
    grep -E '^--- (PASS|FAIL|SKIP)' "$tmp/result"
    if grep -qE -- '--- SKIP|no tests to run' "$tmp/result"; then exit 1; fi
    rm -rf -- "$tmp"
done
