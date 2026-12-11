# v2rayA [![Docker Cloud Build Status](https://img.shields.io/docker/cloud/build/v2rayA/v2raya)](https://hub.docker.com/r/mzz2017/v2raya) [![Travis (.org)](https://img.shields.io/travis/v2rayA/v2rayA?label=travis-ci%20build)](https://travis-ci.org/v2rayA/v2rayA)

[**English**](https://github.com/v2rayA/v2rayA/blob/main/README.md)&nbsp;&nbsp;&nbsp;[**简体中文**](https://github.com/v2rayA/v2rayA/blob/main/README_zh.md)

v2rayA is a V2Ray client supporting global transparent proxy on Linux and system proxy on Windows and macOS, it is compatible with SS (including Shadowsocks 2022), SSR, Trojan(trojan-go), VLESS ML-KEM encryption, Tuic, AnyTLS, ShadowTLS v3, Hysteria2, Mieru and [Juicity](https://github.com/juicity) protocols, plus Clash YAML subscriptions, password-protected (encrypted) subscriptions and the httpupgrade transport. [[SSR protocol list]](https://github.com/v2rayA/shadowsocksR/blob/main/README.md#ss-encrypting-algorithm)

We are committed to providing the simplest operation and meet most needs.

Thanks to the advantages of Web GUI, you can not only use it on your local computer, but also easily deploy it on a router or NAS.

Project：https://github.com/v2rayA/v2rayA


## Usage

v2rayA mainly provides the following methods of installation:

1. Install from apt-source or AUR
2. Docker
3. Our self-built [scoop bucket](https://github.com/v2rayA/v2raya-scoop) (for Windows users)
4. Our self-built [homebrew tap](https://github.com/v2rayA/homebrew-v2raya)
5. Our self-built [OpenWrt repo](https://github.com/v2rayA/v2raya-openwrt) and OpenWrt's official repo(from OpenWrt version 22.03)
6. Microsoft winget: https://winstall.app/apps/v2rayA.v2rayA
7. Ubuntu Snap: https://snapcraft.io/v2raya
8. Binary file and installation package from GitHub releases

See [**v2rayA - Docs**](https://github.com/v2rayA/v2rayA/wiki)

### Importing subscriptions and grouping nodes

Open **Import** to paste a node list, Clash YAML or SIP008 profile, or select a local file. The result shows how many nodes were imported and why entries were skipped. Paste a Karing, Clash or sing-box subscription installation link to review its URL, label and node DNS before downloading it. For an AGE-encrypted subscription, enter its private key or passphrase in the same dialog.

To keep an outbound group in sync with subscriptions, open its settings and enable automatic membership. Select one or more subscriptions, enter a keyword or regular expression for node names, and preview the additions and removals. Once saved, the group updates when a subscription refreshes or you enable or disable a node. If the rule matches no nodes, the group keeps only its previous members that are still enabled. Disabling the last member leaves the group empty.

When a subscription provides a maintenance notice, expand **Provider announcement** in its row. Manual and scheduled subscription refreshes update the message.

### Route traffic from a connection

Open **Tools → Connections** and select **Create routing rule** beside a connection. The editor fills in the exact destination domain or IP. You can narrow the rule to the observed source device, inbound, port or network, choose an outbound, and adjust its priority. To route all traffic from that device, clear the destination and keep the source IP. After saving, use **Detect Rule** on the same row to inspect the match, then open a new connection to verify its actual outbound.

Older versions skipped visual rules whose only condition was TCP or UDP. After upgrading, these rules are marked as previously inactive until you enable them in the editor.

### View hourly traffic

Open the dashboard traffic card, select **Last 24 hours** or **Last 7 days**, and turn on **Record hourly traffic**. The service records upload and download bytes from the main proxy core even when the web interface is closed. Select an hour to see its totals and sampling coverage. Recording is off by default and retains up to seven days of hourly totals.

## Screenshot

<img src="https://i.loli.net/2020/04/19/gt3NqOMiafYbp7L.png" border="0">

## Statement

1. The program does not store any user data in the cloud, and all user data is stored in local.
2. **Do not use this project for illegal purposes.**

## Credits

[hq450/fancyss](https://github.com/hq450/fancyss)

[ToutyRater/v2ray-guide](https://github.com/ToutyRater/v2ray-guide/blob/master/routing/sitedata.md)

[nadoo/glider](https://github.com/nadoo/glider)

[Loyalsoldier/v2ray-rules-dat](https://github.com/Loyalsoldier/v2ray-rules-dat)

[zfl9/ss-tproxy](https://github.com/zfl9/ss-tproxy/blob/master/ss-tproxy)

## Stargazers over time

[![Stargazers over time](https://starchart.cc/v2rayA/v2rayA.svg)](https://starchart.cc/v2rayA/v2rayA)

## License

[![License: AGPL v3-only](https://img.shields.io/badge/License-AGPL%20v3-blue.svg)](https://www.gnu.org/licenses/agpl-3.0)
