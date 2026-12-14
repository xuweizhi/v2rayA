<template>
  <div id="app" :class="`app-shell--${statusState}`">
    <div class="app-ambient-glow" aria-hidden="true"></div>
    <b-navbar ref="navs" fixed-top shadow type="is-light" class="app-navbar">
      <template slot="brand">
        <b-navbar-item href="/">
          <img
            src="@/assets/img/logo2.png"
            alt="v2rayA"
            class="logo no-select"
          />
        </b-navbar-item>
        <b-navbar-item tag="div">
          <button
            id="statusTag"
            type="button"
            class="status-pill"
            :class="[`is-${statusState}`, { 'is-busy': statusBusy }]"
            :disabled="statusBusy || statusState === 'checking'"
            :title="statusActionTitle"
            :aria-label="statusActionTitle"
            @click="handleClickStatus"
          >
            <span class="status-pill__dot" aria-hidden="true"></span>
            <span class="status-pill__label">{{ runningState.running }}</span>
            <i
              v-if="statusBusy"
              class="mdi mdi-loading mdi-spin status-pill__icon"
              aria-hidden="true"
            ></i>
            <i
              v-else-if="statusState === 'running'"
              class="mdi mdi-stop-circle-outline status-pill__icon"
              aria-hidden="true"
            ></i>
            <i
              v-else-if="statusState === 'stopped' || statusState === 'waiting'"
              class="mdi mdi-play-circle-outline status-pill__icon"
              aria-hidden="true"
            ></i>
          </button>
        </b-navbar-item>
        <b-navbar-item tag="div" class="navbar-group">
          <OutboundGroupPanel
            :outbounds="outbounds"
            :current-outbound="activeOutbound"
            :is-mobile="isMobile"
            @settings="handleClickOutboundSetting(null, $event)"
            @add-outbound="handleAddOutbound"
            @changed="handleGroupChanged"
            @groups-updated="updateOutboundGroups"
            @refresh-groups="refreshOutboundGroups"
          />
        </b-navbar-item>
      </template>
      <template slot="start"></template>

      <template slot="end">
        <b-dropdown
          position="is-bottom-left"
          aria-role="menu"
          class="toolsdropdown"
        >
          <button
            slot="trigger"
            class="navbar-item navbar-dropdown-trigger"
            type="button"
          >
            <i class="mdi mdi-tools app-nav-icon" aria-hidden="true"></i>
            <span class="no-select">{{ $t("dashboard.tools") }}</span>
            <i class="mdi mdi-menu-down" aria-hidden="true"></i>
          </button>
          <b-dropdown-item
            v-if="!noviceMode"
            aria-role="menuitem"
            class="no-select"
            @click="openNodeAction('handleClickConnections')"
          >
            <i
              class="mdi mdi-cloud-outline app-menu-icon"
              aria-hidden="true"
            ></i>
            {{ $t("operations.connections") }}
          </b-dropdown-item>
          <b-dropdown-item
            v-if="!noviceMode"
            aria-role="menuitem"
            class="no-select"
            @click="handleClickTraffic"
          >
            <i
              class="mdi mdi-chart-areaspline app-menu-icon"
              aria-hidden="true"
            ></i>
            {{ $t("operations.traffic") }}
          </b-dropdown-item>
          <b-dropdown-item
            v-if="!noviceMode"
            aria-role="menuitem"
            class="no-select"
            @click="openNodeAction('openDetectRule')"
          >
            <i class="mdi mdi-radar app-menu-icon" aria-hidden="true"></i>
            {{ $t("operations.detectRule") }}
          </b-dropdown-item>
          <b-dropdown-item
            aria-role="menuitem"
            class="no-select"
            @click="handleClickDiagnose"
          >
            <i class="mdi mdi-stethoscope app-menu-icon" aria-hidden="true"></i>
            {{ $t("diagnose.title") }}
          </b-dropdown-item>
          <b-dropdown-item
            aria-role="menuitem"
            class="no-select"
            @click="handleClickLogs"
          >
            <i
              class="mdi mdi-text-box-outline app-menu-icon"
              aria-hidden="true"
            ></i>
            {{ $t("common.log") }}
          </b-dropdown-item>
        </b-dropdown>

        <b-navbar-item
          tag="button"
          type="button"
          class="navbar-action"
          @click.native="handleClickSetting"
        >
          <i class="mdi mdi-cog-outline app-nav-icon" aria-hidden="true"></i>
          {{ $t("common.setting") }}
        </b-navbar-item>

        <b-navbar-item
          tag="button"
          type="button"
          class="navbar-action notice-nav-btn"
          :title="$t('notice.title')"
          :aria-label="$t('notice.title')"
          @click.native="handleClickNotices"
        >
          <span class="notice-icon-wrap">
            <i class="mdi mdi-bell-outline app-nav-icon" aria-hidden="true"></i>
            <span v-if="unreadNotices > 0" class="notice-badge">
              {{ unreadNotices > 99 ? "99+" : unreadNotices }}
            </span>
          </span>
          <span class="notice-nav-label">{{ $t("notice.title") }}</span>
        </b-navbar-item>

        <b-navbar-item
          tag="button"
          type="button"
          class="navbar-action"
          :title="themeSwitchLabel"
          :aria-label="themeSwitchLabel"
          @click.native="toggleTheme"
        >
          <i
            :class="
              themePreference === 'auto'
                ? 'mdi mdi-theme-light-dark'
                : isDarkTheme
                ? 'mdi mdi-weather-sunny'
                : 'mdi mdi-weather-night'
            "
            class="app-nav-icon"
            aria-hidden="true"
          ></i>
          <span class="theme-nav-label">{{ themeSwitchLabel }}</span>
        </b-navbar-item>

        <b-dropdown
          position="is-bottom-left"
          aria-role="menu"
          style="margin-right: 10px"
          class="menudropdown"
        >
          <button
            slot="trigger"
            class="navbar-item navbar-dropdown-trigger"
            type="button"
          >
            <i
              class="mdi mdi-account-circle-outline app-nav-icon"
              aria-hidden="true"
            ></i>
            <span class="no-select">{{ username }}</span>
            <i class="mdi mdi-menu-down" aria-hidden="true"></i>
          </button>
          <b-dropdown-item
            custom
            aria-role="menuitem"
            class="menu-section-header"
          >
            {{ $t("common.loggedAs", { username }) }}
          </b-dropdown-item>
          <hr class="dropdown-divider" />
          <b-dropdown-item
            custom
            aria-role="menuitem"
            class="menu-section-title"
          >
            <i class="mdi mdi-earth" aria-hidden="true"></i>
            {{ $t("dashboard.language") }}
          </b-dropdown-item>
          <b-dropdown-item
            v-for="lang of langs"
            :key="lang.code"
            aria-role="menuitem"
            class="no-select lang-menu-item"
            :class="{ 'is-active': lang.flag === currentLocale }"
            @click="handleClickLang(lang.code)"
          >
            <span class="lang-item-label">{{ lang.label }}</span>
            <i
              v-if="lang.flag === currentLocale"
              class="mdi mdi-check lang-item-check"
              aria-hidden="true"
            ></i>
          </b-dropdown-item>
          <hr class="dropdown-divider" />
          <b-dropdown-item
            aria-role="menuitem"
            class="no-select"
            @click="handleClickAppearance"
          >
            <i
              class="mdi mdi-palette-outline app-menu-icon"
              aria-hidden="true"
            ></i>
            {{ $t("appearance.title") }}
          </b-dropdown-item>
          <b-dropdown-item
            aria-role="menuitem"
            class="no-select"
            @click="handleClickAbout"
          >
            <i
              class="mdi mdi-information-outline app-menu-icon"
              aria-hidden="true"
            ></i>
            {{ $t("common.about") }}
          </b-dropdown-item>
          <b-dropdown-item
            value="logout"
            aria-role="menuitem"
            class="no-select"
            @click="handleClickLogout"
          >
            <i class="mdi mdi-logout app-menu-icon" aria-hidden="true"></i>
            {{ $t("operations.logout") }}
          </b-dropdown-item>
        </b-dropdown>
      </template>
    </b-navbar>
    <node
      ref="nodeRef"
      v-model="runningState"
      :outbound="outboundName"
      :outbounds="outbounds"
      :observatory="observatory"
      :outbound-strategy="outboundStrategies[outboundName] || 'leastping'"
      :load-balance-valid="loadBalanceValid"
      @novice-mode-change="handleNoviceModeChange"
      @groups-changed="refreshOutboundGroups"
    >
      <DashboardSummary
        ref="dashboardSummary"
        :traffic="traffic"
        :running-state="runningState"
        :outbound="activeOutbound"
        :novice-mode="noviceMode"
        :connected-count="connectedNodeCount"
        @traffic="handleClickTraffic"
        @diagnose="handleClickDiagnose"
        @settings="handleClickSetting"
        @logs="handleClickLogs"
        @active-nodes="openNodeAction('toggleSidebar')"
      />
    </node>
    <b-modal
      :active.sync="loginModalActive"
      :can-cancel="false"
      has-modal-card
      trap-focus
      aria-role="dialog"
      aria-modal
      class="modal-login modal-login-app"
    >
      <ModalLogin :first="loginModalFirst" @close="loginModalActive = false" />
    </b-modal>
    <div id="login"></div>
  </div>
</template>

<script>
import ModalSetting from "@/components/modalSetting";
import node from "@/node";
import { ensureLocale } from "@/plugins/i18n";
import { Base64 } from "js-base64";
import ModalCustomAddress from "@/components/modalCustomPorts";
import ModalOutboundSetting from "@/components/modalOutboundSetting";
import OutboundGroupPanel from "@/components/outboundGroupPanel";
import { parseURL } from "@/assets/js/utils";
import { waitingConnected } from "@/assets/js/networkInspect";
import axios from "@/plugins/axios";
import ModalLog from "@/components/modalLog";
import ModalLogin from "@/components/modalLogin";
import ModalTraffic from "@/components/modalTraffic";
import ModalDiagnose from "@/components/modalDiagnose";
import ModalNotice from "@/components/modalNotice";
import ModalAbout from "@/components/modalAbout";
import ModalAppearance from "@/components/modalAppearance";
import { applyAppearanceSettings } from "@/assets/js/appearance";
import DashboardSummary from "@/components/dashboardSummary";

export default {
  components: { node, OutboundGroupPanel, ModalLogin, DashboardSummary },
  data() {
    return {
      ws: null,
      observatory: null,
      loginModalActive: false,
      loginModalFirst: false,
      showSidebar: true,
      statusBusy: false,
      unreadNotices: 0,
      viewportWidth: typeof window !== "undefined" ? window.innerWidth : 1280,
      currentLocale: this.$i18n.locale,
      languageRequest: 0,
      runningState: {
        status: "checking",
        running: this.$t("common.checkRunning"),
        networkPaused: false,
        connectedServer: null,
        outboundToServerName: {},
      },
      noviceMode: false,
      loadBalanceValid: localStorage["loadBalanceValid"] === "true",
      langs: [
        { code: "zh_CN", label: "中文-中国", flag: "zh" },
        { code: "en_US", label: "English-US", flag: "en" },
        { code: "fa_IR", label: "فارسی", flag: "fa" },
        { code: "ru_RU", label: "Русский", flag: "ru" },
        { code: "pt_BR", label: "Português-Brasil", flag: "pt" },
      ],
      activeOutbound: "proxy",
      outboundName: "proxy",
      outbounds: ["proxy"],
      outboundStrategies: {},
      outboundDropdownHover: {},
      updateOutboundDropdown: true,
      themePreference: "auto",
      systemDark: window.matchMedia("(prefers-color-scheme: dark)").matches,
      wsReconnectTimer: null,
      appDestroyed: false,
      traffic: {
        up: 0,
        down: 0,
        upTotal: 0,
        downTotal: 0,
        samples: [],
      },
    };
  },
  computed: {
    username() {
      let token = localStorage["token"];
      if (!token) {
        return this.$t("common.notLogin");
      }
      let payload = JSON.parse(Base64.decode(token.split(".")[1]));
      return payload["uname"];
    },
    isMobile() {
      return this.viewportWidth < 800;
    },
    statusState() {
      if (this.runningState.status) {
        return this.runningState.status;
      }
      if (this.runningState.running === this.$t("common.isRunning"))
        return "running";
      if (this.runningState.running === this.$t("common.waitingNetwork"))
        return "waiting";
      if (this.runningState.running === this.$t("common.notRunning"))
        return "stopped";
      return "checking";
    },
    statusActionTitle() {
      if (this.statusState === "running") {
        return this.$t("dashboard.clickToStop");
      }
      if (this.statusState === "stopped" || this.statusState === "waiting") {
        return this.$t("dashboard.clickToStart");
      }
      return this.runningState.running;
    },
    connectedNodeCount() {
      const list = this.runningState.connectedServer;
      if (!Array.isArray(list)) return 0;
      return list.filter((s) => (s.outbound || "proxy") === this.activeOutbound)
        .length;
    },
    currentLangLabel() {
      const lang = this.langs.find((l) => l.flag === this.currentLocale);
      return lang ? lang.label : "中文-中国";
    },
    isDarkTheme() {
      if (this.themePreference === "dark") return true;
      if (this.themePreference === "light") return false;
      return this.systemDark;
    },
    themeSwitchLabel() {
      if (this.themePreference === "auto") return this.$t("common.autoTheme");
      if (this.themePreference === "dark") return this.$t("common.darkTheme");
      return this.$t("common.lightTheme");
    },
  },
  mounted() {
    this._groupsRequest = 0;
    console.log("app created");
    this.initTheme();
    applyAppearanceSettings();
    this._onWindowResize = () => {
      this.viewportWidth = window.innerWidth;
    };
    window.addEventListener("resize", this._onWindowResize);
    let ba = localStorage.getItem("backendAddress");
    if (ba) {
      let u = parseURL(ba);
      document.title = `v2rayA - ${u.host}:${u.port}`;
    }
    // 没有 token：先检查是否需要注册，避免触发需要认证的请求导致 401 二次弹窗
    if (!localStorage["token"]) {
      // 使用重试机制确保注册页面可靠弹出
      const checkAccount = (retries = 3) => {
        if (this.appDestroyed) return;
        this.$axios({
          url: apiRoot + "/account",
          method: "get",
        })
          .then((res) => {
            if (this.appDestroyed) return;
            if (res.data.code === "SUCCESS") {
              const hasAnyAccounts = !!(
                res.data.data && res.data.data.hasAnyAccounts
              );
              // first=true -> register flow, first=false -> login flow
              this.showLoginModal(!hasAnyAccounts);
            }
          })
          .catch(() => {
            if (retries > 0 && !this.appDestroyed) {
              // 网络错误时延迟重试，避免因后端尚未就绪而错过注册页面
              setTimeout(() => checkAccount(retries - 1), 2000);
            }
          });
      };
      checkAccount();
      // 无 token 时跳过需要认证的请求，注册/登录后会自动 remount
      return;
    }
    this.$axios({
      url: apiRoot + "/version",
    }).then((res) => {
      if (res.data.code === "SUCCESS") {
        let toastConf = {
          message: this.$t(
            res.data.data.dockerMode ? "welcome.docker" : "welcome.default",
            { version: res.data.data.version }
          ),
          type: "is-dark",
          position: "is-top",
          duration: 3000,
          queue: false,
        };
        if (res.data.data.foundNew) {
          toastConf.duration = 5000;
          toastConf.message +=
            ". " +
            this.$t("welcome.newVersion", {
              version: res.data.data.remoteVersion,
            });
          toastConf.type = "is-success";
        }
        this.$buefy.toast.open(toastConf);
        localStorage["docker"] = res.data.data.dockerMode;
        localStorage["version"] = res.data.data.version;
        if (res.data.data.coreVersionValid === false) {
          this.$buefy.toast.open({
            message: this.$t("version.coreVersionMismatch", {
              err: res.data.data.coreVersionErr || "",
            }),
            type: "is-danger",
            position: "is-top",
            queue: false,
            duration: 0,
          });
        } else if (res.data.data.serviceValid === false) {
          this.$buefy.toast.open({
            message: this.$t("version.v2rayInvalid"),
            type: "is-danger",
            position: "is-top",
            queue: false,
            duration: 10000,
          });
        }
        localStorage["lite"] = res.data.data.lite;
        localStorage["loadBalanceValid"] = res.data.data.loadBalanceValid;
        this.loadBalanceValid = !!res.data.data.loadBalanceValid;
        localStorage["variant"] = res.data.data.variant;
        localStorage["coreVersionValid"] = res.data.data.coreVersionValid;
        localStorage["coreVersionErr"] = res.data.data.coreVersionErr || "";
      }
    });
    this.refreshOutboundGroups();
    this.connectWsMessage();
    this.loadUnreadNotices();
  },
  beforeDestroy() {
    this.appDestroyed = true;
    if (this._onWindowResize) {
      window.removeEventListener("resize", this._onWindowResize);
    }
    if (this.wsReconnectTimer) {
      clearTimeout(this.wsReconnectTimer);
      this.wsReconnectTimer = null;
    }
    if (this.ws) {
      this.ws.onclose = null;
      this.ws.close();
      this.ws = null;
    }
    if (this._darkMediaQuery && this._onSystemThemeChange) {
      this._darkMediaQuery.removeEventListener(
        "change",
        this._onSystemThemeChange
      );
    }
    if (this._onThemeChangeRequest) {
      window.removeEventListener("va-theme-change", this._onThemeChangeRequest);
    }
  },
  methods: {
    openNodeAction(method) {
      const nodeRef = this.$refs.nodeRef;
      if (nodeRef && typeof nodeRef[method] === "function") {
        nodeRef[method]();
      }
    },
    handleNoviceModeChange(novice) {
      this.noviceMode = !!novice;
      if (this.$refs.nodeRef) {
        this.$refs.nodeRef.novice = this.noviceMode;
      }
    },
    showLoginModal(first) {
      this.loginModalFirst = first;
      this.loginModalActive = true;
    },
    connectWsMessage() {
      const token = localStorage.getItem("token");
      if (!token || this.appDestroyed) return;
      const that = this;
      let url = apiRoot;
      if (!url.trim() || url.startsWith("/")) {
        url = location.protocol + "//" + location.host + url;
      }
      let protocol = "ws";
      let u = parseURL(url);
      if (u.protocol === "https") {
        protocol = "wss";
      }
      let basePath = u.path;
      if (basePath.endsWith("/api")) {
        basePath = basePath.slice(0, -4);
      }
      url = `${protocol}://${u.host}:${
        u.port
      }${basePath}/api/message?Authorization=${encodeURIComponent(token)}`;
      if (this.ws) {
        this.ws.onclose = null;
        this.ws.close();
        this.ws = null;
      }
      const ws = new WebSocket(url);
      // WebSocket 重连指数退避参数
      if (typeof this._wsRetries === "undefined") {
        this._wsRetries = 0;
      }
      ws.onopen = () => {
        // console.log("ws opened");
        this._wsRetries = 0; // 连接成功后重置重试计数
        // Re-sync running state on every (re)connect.  WebSocket messages are
        // not replayed, so if the connection was broken while Tun was setting up
        // routes the frontend might miss the running_state message and stay
        // stuck on "检测中" (Checking) forever.
        this.refreshOutboundGroups();
        this.$nextTick(() => {
          if (this.$refs.nodeRef) {
            this.$refs.nodeRef.syncLatestNodeOverview();
          }
        });
      };
      ws.onmessage = (msg) => {
        msg.data && that.handleMessage(JSON.parse(msg.data));
      };
      ws.onclose = () => {
        ws.onmessage = null;
        if (that.ws === ws) {
          that.ws = null;
        }
        if (that.appDestroyed || !localStorage.getItem("token")) return;
        that.recordTraffic({ up: 0, down: 0 });
        // 指数退避重连：1s, 2s, 4s, 8s... 最大 30 秒
        const delay = Math.min(1000 * Math.pow(2, that._wsRetries), 30000);
        that._wsRetries++;
        if (that.wsReconnectTimer) clearTimeout(that.wsReconnectTimer);
        that.wsReconnectTimer = setTimeout(() => {
          that.wsReconnectTimer = null;
          if (
            !that.appDestroyed &&
            that.ws === null &&
            localStorage.getItem("token")
          ) {
            that.connectWsMessage();
          }
        }, delay);
      };
      this.ws = ws;
    },
    handleMessage(msg) {
      if (
        msg.type === "observatory" &&
        msg.body.outboundName === this.outboundName &&
        (this.outboundStrategies[this.outboundName] || "leastping") ===
          "leastping"
      ) {
        this.observatory = msg;
      }
      if (msg.type === "running_state" && msg.body) {
        if (msg.body.running === false) {
          this.recordTraffic({ up: 0, down: 0 });
          this.$refs.nodeRef &&
            this.$refs.nodeRef.notifyStopped(!!msg.body.networkPaused);
        } else {
          this.refreshOutboundGroups();
          this.$refs.nodeRef &&
            this.$refs.nodeRef.notifyRunning(!!msg.body.networkPaused);
        }
      }
      if (msg.type === "traffic" && msg.body) {
        this.recordTraffic(msg.body);
      }
    },
    recordTraffic(body) {
      const safeNumber = (value, fallback = 0) => {
        const parsed = Number(value);
        return Number.isFinite(parsed) && parsed >= 0 ? parsed : fallback;
      };
      this.traffic.up = safeNumber(body.up);
      this.traffic.down = safeNumber(body.down);
      this.traffic.upTotal = safeNumber(body.upTotal, this.traffic.upTotal);
      this.traffic.downTotal = safeNumber(
        body.downTotal,
        this.traffic.downTotal
      );
      this.traffic.samples.push({
        up: this.traffic.up,
        down: this.traffic.down,
        time: Date.now(),
      });
      if (this.traffic.samples.length > 60) {
        this.traffic.samples.splice(0, this.traffic.samples.length - 60);
      }
    },
    handleClickDiagnose() {
      this.$buefy.modal.open({
        parent: this,
        component: ModalDiagnose,
        hasModalCard: true,
        props: { initialOutbound: this.activeOutbound },
      });
    },
    handleClickTraffic() {
      this.$buefy.modal.open({
        parent: this,
        component: ModalTraffic,
        hasModalCard: true,
        canCancel: true,
        props: {
          traffic: this.traffic,
        },
      });
    },
    handleOutboundDropdownActiveChange(active) {
      if (active) {
        this.updateOutboundDropdown = false;
        this.updateOutboundDropdown = true;
      }
    },
    handleGroupChanged() {
      this.refreshOutboundGroups();
      // Refresh node.vue's data after group membership change from the panel
      if (this.$refs.nodeRef && this.$refs.nodeRef.ready) {
        this.$refs.nodeRef.syncLatestNodeOverview();
      }
    },
    async refreshOutboundGroups() {
      const request = ++this._groupsRequest;
      try {
        const res = await this.$axios({ url: apiRoot + "/outbounds" });
        if (request === this._groupsRequest && res.data.code === "SUCCESS") {
          this.updateOutboundGroups(res.data.data);
        }
      } catch (err) {
        console.debug("Unable to refresh proxy groups", err);
      }
    },
    updateOutboundGroups(data) {
      ++this._groupsRequest;
      const active = data.activeOutbound || "proxy";
      this.outbounds = this.normalizeOutbounds(data.outbounds);
      this.outboundStrategies = data.strategies || {};
      this.observatory = null;
      const resolvedActive = this.outbounds.includes(active) ? active : "proxy";
      this.activeOutbound = resolvedActive;
      this.outboundName = resolvedActive;
    },
    normalizeOutbounds(outbounds) {
      const seen = new Set();
      const normalized = [];
      if (outbounds instanceof Array) {
        for (const outbound of outbounds) {
          if (typeof outbound !== "string") {
            continue;
          }
          if (!outbound || seen.has(outbound)) {
            continue;
          }
          seen.add(outbound);
          normalized.push(outbound);
        }
      }
      if (!seen.has("proxy")) {
        normalized.unshift("proxy");
      }
      return normalized;
    },
    outboundNameDecorator(outbound) {
      if (this.runningState.outboundToServerName[outbound]) {
        if (
          typeof this.runningState.outboundToServerName[outbound] === "number"
        ) {
          return `${outbound} - ${this.$t("common.loadBalance")} (${
            this.runningState.outboundToServerName[outbound]
          })`;
        } else {
          return `${outbound} - ${this.runningState.outboundToServerName[outbound]}`;
        }
      }
      return outbound;
    },
    handleAddOutbound() {
      this.$buefy.dialog.prompt({
        message: this.$t("outbound.addMessage"),
        inputAttrs: {
          maxlength: 10,
        },
        trapFocus: true,
        onConfirm: (value) => {
          const outbound = (value || "").trim();
          if (!outbound) {
            return;
          }
          let cancel;
          waitingConnected(
            this.$axios({
              url: apiRoot + "/outbound",
              method: "post",
              data: {
                outbound,
              },
              cancelToken: new axios.CancelToken(function executor(c) {
                cancel = c;
              }),
            })
              .then((res) => {
                if (res.data.code === "SUCCESS") {
                  this.$buefy.toast.open({
                    message: this.$t("common.success"),
                    type: "is-success",
                    duration: 2000,
                    position: "is-top",
                    queue: false,
                  });
                  this.updateOutboundGroups(res.data.data);
                } else {
                  this.$buefy.toast.open({
                    message: res.data.message,
                    type: "is-warning",
                    duration: 5000,
                    position: "is-top",
                    queue: false,
                  });
                }
              })
              .catch(() => {}),
            3 * 1000,
            cancel
          );
        },
      });
    },
    handleDeleteOutbound(outbound) {
      let cancel;
      waitingConnected(
        this.$axios({
          url: apiRoot + "/outbound",
          method: "delete",
          data: {
            outbound,
          },
          cancelToken: new axios.CancelToken(function executor(c) {
            cancel = c;
          }),
        })
          .then((res) => {
            if (res.data.code === "SUCCESS") {
              this.$buefy.toast.open({
                message: this.$t("common.success"),
                type: "is-success",
                duration: 2000,
                position: "is-top",
                queue: false,
              });
              this.updateOutboundGroups(res.data.data);
              if (this.outboundName === outbound) {
                this.outboundName = this.activeOutbound || "proxy";
              }
              if (
                outbound in this.runningState.outboundToServerName &&
                Array.isArray(this.runningState.connectedServer)
              ) {
                this.runningState.connectedServer =
                  this.runningState.connectedServer.filter(
                    (cs) => cs.outbound !== outbound
                  );
              }
              if (this.$refs.nodeRef) {
                if (
                  typeof this.$refs.nodeRef.updateConnectView === "function"
                ) {
                  this.$refs.nodeRef.updateConnectView();
                }
                if (
                  typeof this.$refs.nodeRef.syncLatestNodeOverview ===
                  "function"
                ) {
                  this.$refs.nodeRef.syncLatestNodeOverview();
                }
              }
            } else {
              this.$buefy.toast.open({
                message: res.data.message,
                type: "is-warning",
                duration: 5000,
                position: "is-top",
                queue: false,
              });
            }
          })
          .catch(() => {}),
        3 * 1000,
        cancel
      );
    },
    handleClickOutboundSetting(event, outbound) {
      if (event) event.stopPropagation();
      const that = this;
      this.$buefy.modal.open({
        parent: this,
        component: ModalOutboundSetting,
        hasModalCard: true,
        canCancel: true,
        props: {
          outbound: outbound,
        },
        events: {
          saved(strategy) {
            that.$set(that.outboundStrategies, outbound, strategy);
            that.observatory = null;
            if (that.$refs.nodeRef) that.$refs.nodeRef.syncLatestNodeOverview();
          },
          delete() {
            that.handleDeleteOutbound(outbound);
          },
        },
      });
    },
    async handleClickLang(langCode) {
      const lang = this.langs.find((l) => l.code === langCode);
      if (!lang) return;
      const request = ++this.languageRequest;
      try {
        await ensureLocale(lang.flag);
      } catch {
        if (!this.appDestroyed && request === this.languageRequest) {
          this.$buefy.toast.open({
            message: this.$t("common.languageLoadError"),
            type: "is-warning",
          });
        }
        return;
      }
      if (this.appDestroyed || request !== this.languageRequest) return;
      localStorage["_lang"] = lang.flag;
      this.currentLocale = lang.flag;
      this.$i18n.locale = lang.flag;
      const labelMap = {
        running: this.$t("common.isRunning"),
        stopped: this.$t("common.notRunning"),
        waiting: this.$t("common.waitingNetwork"),
        checking: this.$t("common.checkRunning"),
      };
      this.runningState.running =
        labelMap[this.statusState] || this.$t("common.checkRunning");
      if (
        this.$refs.nodeRef &&
        typeof this.$refs.nodeRef.refreshStatusLabel === "function"
      ) {
        this.$refs.nodeRef.refreshStatusLabel();
      }
    },
    loadUnreadNotices() {
      if (!localStorage["token"]) return;
      this.$axios({ url: apiRoot + "/notices", method: "get" })
        .then((res) => {
          if (res.data && res.data.code === "SUCCESS" && res.data.data) {
            this.unreadNotices = res.data.data.unread || 0;
          }
        })
        .catch(() => {});
    },
    handleClickNotices() {
      this.$buefy.modal.open({
        parent: this,
        component: ModalNotice,
        hasModalCard: true,
        canCancel: true,
        events: {
          read: this.loadUnreadNotices,
        },
      });
    },
    handleOnOutboundMouseEnter(outbound) {
      this.outboundDropdownHover = { [outbound]: true };
    },
    handleOnOutboundMouseLeave() {
      this.outboundDropdownHover = {};
    },
    handleClickSetting() {
      const that = this;
      this.$buefy.modal.open({
        parent: this,
        component: ModalSetting,
        hasModalCard: true,
        canCancel: true,
        events: {
          clickPorts() {
            that.$buefy.modal.open({
              parent: that,
              component: ModalCustomAddress,
              hasModalCard: true,
              canCancel: true,
              customClass: "modal-custom-ports",
            });
          },
          "notices-read": this.loadUnreadNotices,
          "novice-change"(novice) {
            that.handleNoviceModeChange(novice);
          },
          "settings-updated"() {
            if (that.$refs.dashboardSummary)
              that.$refs.dashboardSummary.refreshSetting();
          },
        },
      });
    },
    handleClickAppearance() {
      this.$buefy.modal.open({
        parent: this,
        component: ModalAppearance,
        hasModalCard: true,
        canCancel: true,
      });
    },
    handleClickAbout() {
      this.$buefy.modal.open({
        parent: this,
        component: ModalAbout,
        hasModalCard: true,
        canCancel: true,
      });
    },
    handleClickStatus() {
      if (this.statusBusy) return;
      const applyStatusPayload = (data, defaultRunning) => {
        const running =
          data && data.running !== undefined ? !!data.running : defaultRunning;
        const node = this.$refs.nodeRef;
        if (data?.touch && node?.ready) {
          if (!node.applyConnectionState({ ...data, running }))
            node.syncLatestNodeOverview(true);
          return;
        }
        const networkPaused = !!(data && data.networkPaused);
        const status = running
          ? "running"
          : networkPaused
          ? "waiting"
          : "stopped";
        const label = running
          ? this.$t("common.isRunning")
          : networkPaused
          ? this.$t("common.waitingNetwork")
          : this.$t("common.notRunning");
        Object.assign(this.runningState, {
          status,
          running: label,
          networkPaused,
          connectedServer:
            data && data.touch
              ? data.touch.connectedServer
              : this.runningState.connectedServer,
        });
      };
      if (this.statusState === "stopped" || this.statusState === "waiting") {
        let cancel;
        this.statusBusy = true;
        waitingConnected(
          this.$axios({
            url: apiRoot + "/v2ray",
            method: "post",
            cancelToken: new axios.CancelToken(function executor(c) {
              cancel = c;
            }),
          })
            .then((res) => {
              if (res.data.code === "SUCCESS") {
                applyStatusPayload(res.data.data, true);
              } else {
                this.$buefy.toast.open({
                  message: res.data.message,
                  type: "is-warning",
                  duration: 5000,
                  position: "is-top",
                  queue: false,
                });
              }
            })
            .catch((err) => {
              if (!axios.isCancel(err)) {
                this.$buefy.toast.open({
                  message:
                    err?.response?.data?.message ||
                    err?.message ||
                    this.$t("common.fail"),
                  type: "is-warning",
                  duration: 5000,
                  position: "is-top",
                  queue: false,
                });
              }
            })
            .finally(() => {
              this.statusBusy = false;
            }),
          3 * 1000,
          cancel
        );
      } else if (this.statusState === "running") {
        this.statusBusy = true;
        this.$axios({
          url: apiRoot + "/v2ray",
          method: "delete",
        })
          .then((res) => {
            if (res.data.code === "SUCCESS") {
              applyStatusPayload(res.data.data, false);
            } else {
              this.$buefy.toast.open({
                message: res.data.message,
                type: "is-warning",
                duration: 5000,
                position: "is-top",
                queue: false,
              });
            }
          })
          .catch((err) => {
            this.$buefy.toast.open({
              message:
                err?.response?.data?.message ||
                err?.message ||
                this.$t("common.fail"),
              type: "is-warning",
              duration: 5000,
              position: "is-top",
              queue: false,
            });
          })
          .finally(() => {
            this.statusBusy = false;
          });
      }
    },
    handleClickLogout() {
      localStorage.removeItem("token");
      this.$remount();
    },
    initTheme() {
      const stored = localStorage.getItem("theme");
      this.themePreference =
        stored === "dark" || stored === "light" ? stored : "auto";
      this._darkMediaQuery = window.matchMedia("(prefers-color-scheme: dark)");
      this._onSystemThemeChange = (e) => {
        this.systemDark = e.matches;
        this.applyThemeClass();
      };
      this._darkMediaQuery.addEventListener(
        "change",
        this._onSystemThemeChange
      );
      this._onThemeChangeRequest = (e) => {
        const pref = e && e.detail;
        if (pref === "auto" || pref === "light" || pref === "dark") {
          this.setThemePreference(pref);
        }
      };
      window.addEventListener("va-theme-change", this._onThemeChangeRequest);
      this.applyThemeClass();
    },
    applyThemeClass() {
      document.body.classList.toggle("theme-dark", this.isDarkTheme);
      document.documentElement.classList.toggle("theme-dark", this.isDarkTheme);
    },
    setThemePreference(pref) {
      this.themePreference = pref;
      localStorage.setItem("theme", pref);
      this.applyThemeClass();
      window.dispatchEvent(new CustomEvent("va-theme-sync", { detail: pref }));
    },
    toggleTheme() {
      const order = ["auto", "light", "dark"];
      const idx = order.indexOf(this.themePreference);
      this.setThemePreference(order[(idx + 1) % order.length]);
    },
    handleClickLogs() {
      this.$buefy.modal.open({
        parent: this,
        component: ModalLog,
        hasModalCard: true,
        canCancel: true,
      });
    },
  },
};
</script>

<style lang="scss">
@import "assets/scss/reset.scss";
@import "assets/scss/dark-theme.scss";
@import "assets/scss/ui-styles.scss";
</style>

<style lang="scss" scoped>
#app {
  margin: 0;
  position: relative;
}

.app-ambient-glow {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  height: 300px;
  pointer-events: none;
  z-index: -1;
  background: var(--va-ambient-idle);
  transition: background 0.5s ease;
}

.app-shell--running .app-ambient-glow {
  background: var(--va-ambient-running);
}

.app-shell--waiting .app-ambient-glow {
  background: var(--va-ambient-waiting);
}

.menucontainer {
  padding: 20px;
}

.logo {
  min-height: 2.15rem;
  margin-left: 0.4rem;
  margin-right: 0.4rem;
  transition: transform 0.2s ease;

  &:hover {
    transform: scale(1.04);
  }
}

.app-nav-icon {
  margin-right: 0.3rem;
  font-size: 1.18em;
}

.app-menu-icon {
  margin-right: 0.45rem;
  font-size: 1.05em;
  vertical-align: middle;
}

.status-pill {
  appearance: none;
  display: inline-flex;
  align-items: center;
  gap: 0.42rem;
  padding: 0.34rem 0.82rem;
  border-radius: 999px;
  border: 1px solid transparent;
  font: inherit;
  font-size: 0.82rem;
  font-weight: 600;
  letter-spacing: 0.01em;
  white-space: nowrap;
  cursor: pointer;
  transition: transform 0.14s ease, box-shadow 0.18s ease,
    background-color 0.16s ease, border-color 0.16s ease, color 0.16s ease;

  &:disabled {
    cursor: default;
    opacity: 0.72;
  }

  &.is-running {
    background: var(--va-success-soft);
    border-color: rgba(16, 185, 129, 0.45);
    color: var(--va-success-text, var(--va-success));
    box-shadow: 0 2px 10px rgba(16, 185, 129, 0.14);

    .status-pill__dot {
      background: var(--va-success);
      animation: va-status-pulse 2.2s infinite;
    }

    &:hover:not(:disabled) {
      background: linear-gradient(180deg, #15c68a 0%, #059669 100%);
      border-color: #059669;
      color: #ffffff;
      transform: translateY(-1px);
      box-shadow: 0 4px 14px rgba(16, 185, 129, 0.32);

      .status-pill__dot {
        background: #ffffff;
      }
    }
  }

  &.is-stopped {
    background: linear-gradient(
      180deg,
      var(--va-btn-top) 0%,
      var(--va-btn-bottom) 100%
    );
    border-color: var(--va-border-strong);
    color: var(--va-text);
    box-shadow: var(--va-shadow-xs);

    &:hover:not(:disabled) {
      background: linear-gradient(
        180deg,
        var(--va-primary-grad-top) 0%,
        var(--va-primary-grad-bottom) 100%
      );
      border-color: var(--va-primary-grad-bottom);
      color: #ffffff;
      transform: translateY(-1px);
      box-shadow: var(--va-shadow-primary);
    }
  }

  &.is-waiting {
    background: var(--va-warning-soft);
    border-color: rgba(245, 158, 11, 0.48);
    color: var(--va-warning-text, var(--va-warning));

    &:hover:not(:disabled) {
      background: linear-gradient(180deg, #f7a61c 0%, #d97706 100%);
      border-color: #d97706;
      color: #ffffff;
      transform: translateY(-1px);
    }
  }

  &.is-checking {
    background: var(--va-surface-subtle);
    border-color: var(--va-border);
    color: var(--va-text-muted);
  }
}

.status-pill__dot {
  width: 0.48rem;
  height: 0.48rem;
  border-radius: 50%;
  background: currentColor;
  flex-shrink: 0;
}

.status-pill__icon {
  font-size: 1.05em;
  line-height: 1;
}

.notice-icon-wrap {
  position: relative;
  display: inline-flex;
  align-items: center;
}

.notice-badge {
  position: absolute;
  top: -0.35rem;
  right: -0.25rem;
  min-width: 1.05rem;
  height: 1.05rem;
  padding: 0 0.25rem;
  border-radius: 999px;
  background: var(--va-danger);
  color: #ffffff;
  font-size: 0.65rem;
  font-weight: 700;
  line-height: 1.05rem;
  text-align: center;
}

.notice-nav-label,
.theme-nav-label {
  display: none;
}

.menu-section-header {
  font-size: 0.8rem;
  color: var(--va-text-muted);
}

.menu-section-title {
  font-size: 0.72rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--va-text-subtle);
  padding-top: 0.25rem;
  padding-bottom: 0.25rem;
}

.lang-menu-item {
  display: flex !important;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.lang-item-check {
  color: var(--va-primary);
  font-size: 1rem;
}

.navbar-action,
.navbar-dropdown-trigger {
  appearance: none;
  border: 0;
  background-color: transparent;
  color: inherit;
  cursor: pointer;
  font: inherit;
  text-align: left;
}

.navbar-action:focus-visible,
.navbar-dropdown-trigger:focus-visible,
.status-pill:focus-visible {
  outline: 2px solid var(--va-primary);
  outline-offset: -2px;
}

@media screen and (max-width: 959px) {
  .notice-nav-label,
  .theme-nav-label {
    display: inline;
  }
}
</style>

<style lang="scss">
html {
  #app {
    min-height: calc(100vh - 3.5rem);
  }
}

.app-navbar.navbar.is-light {
  background-color: var(--va-navbar-bg);
  backdrop-filter: saturate(180%) blur(16px);
  -webkit-backdrop-filter: saturate(180%) blur(16px);
  border-bottom: 1px solid var(--va-border);
  box-shadow: 0 1px 0 rgba(15, 23, 42, 0.03);
}

.app-navbar .navbar-end {
  align-items: center;
  gap: 0.2rem;
  padding-right: 0.35rem;
}

.app-navbar .navbar-end .navbar-action,
.app-navbar .navbar-end .navbar-dropdown-trigger {
  border-radius: 8px;
  padding: 0.42rem 0.68rem;
  height: auto;
  font-size: 0.87rem;
  font-weight: 500;
  transition: background-color 0.14s ease, color 0.14s ease;

  &:hover {
    background-color: var(--va-surface-hover) !important;
    color: var(--va-primary) !important;
  }
}

@media screen and (max-width: 1023px) {
  .dropdown.is-mobile-modal .dropdown-menu {
    left: 0 !important;
    right: 0 !important;
    margin: auto;
    transform: unset !important;
  }
}

@media screen and (max-width: 959px) {
  .app-navbar.navbar {
    display: block;
  }

  .app-navbar .navbar-brand {
    align-items: stretch;
    display: flex;
  }

  .app-navbar .navbar-brand > .navbar-item {
    align-items: center;
    display: flex;
    min-width: 0;
  }

  .app-navbar .navbar-burger {
    display: block;
    flex: 0 0 3rem;
    height: 3.25rem;
  }

  .app-navbar .navbar-brand > .navbar-group {
    flex: 1 1 auto;
  }

  .app-navbar .ogp-wrapper,
  .app-navbar .ogp-trigger {
    max-width: 100%;
    min-width: 0;
  }

  .app-navbar .ogp-trigger span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .app-navbar .navbar-menu,
  .app-navbar .navbar-start,
  .app-navbar .navbar-end {
    display: block;
  }

  .app-navbar .navbar-menu {
    display: none;
    max-height: calc(100vh - 3.5rem);
    overflow: auto;
    padding: 0.5rem 0;
    background: var(--va-surface);
    box-shadow: var(--va-shadow-md);
  }

  .app-navbar .navbar-menu.is-active {
    display: block;
  }

  .app-navbar .navbar-menu .navbar-item,
  .app-navbar .navbar-menu .navbar-link {
    align-items: center;
    display: flex;
    width: 100%;
  }

  .app-navbar .navbar-end {
    margin-left: 0;
  }

  .app-navbar .dropdown,
  .app-navbar .dropdown-trigger {
    display: block;
    width: 100%;
  }
}

.dropdown-item:focus:not(:focus-visible) {
  outline: none !important;
}

.no-select {
  user-select: none;
  -webkit-user-drag: none;
}

.menudropdown .dropdown-item {
  font-size: 0.85rem;
}

.leave-right {
  margin-right: 0.6rem;
}

.lazy {
  p {
    margin: 0.5em 0;
  }
}

a.navbar-item:focus,
a.navbar-item:focus-within,
a.navbar-item:hover,
a.navbar-item.is-active,
.navbar-link:focus,
.navbar-link:focus-within,
.navbar-link:hover,
.navbar-link.is-active,
.is-link,
a {
  color: var(--va-link);
}

.icon-loading_ico-copy {
  font-size: 2.5rem;
  color: var(--va-text-subtle);
  animation: loading-rotate 2s infinite linear;
}

.modal-custom-ports {
  z-index: 999;
}

/* Keep App-level login modal above any other modal overlays. */
.modal-login-app {
  z-index: 5000 !important;
}

.modal-login-app .modal-background {
  z-index: 0 !important;
}

.modal-login-app .modal-content,
.modal-login-app .animation-content,
.modal-login-app .modal-card {
  position: relative;
  z-index: 1 !important;
  pointer-events: auto !important;
}

.after-line-dot5 {
  p {
    margin-bottom: 0.5em;
  }
}

.about-small {
  font-size: 0.85em;
  text-indent: 1em;
  color: var(--va-text-muted);
}

.margin-right-2em {
  margin-right: 2em;
}

.justify-content-space-between {
  justify-content: space-between;
}

.padding-right-1rem {
  padding-right: 2rem !important;
}

.dropdown-menu .is-fullwidth {
  width: 100%;
}

.dropdown-menu .outbound-setting {
  position: absolute;
  right: -1.5rem;
  top: 0;
  font-size: 1rem;
}

.navbar-item .dropdown-menu .dropdown-content {
  max-height: calc(100vh - 60px);
  overflow-y: auto;
}
</style>
