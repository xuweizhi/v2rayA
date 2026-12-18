<template>
  <div class="modal-card modal-setting">
    <header class="modal-card-head">
      <p class="modal-card-title">{{ $t("common.setting") }}</p>
      <button
        type="button"
        class="delete"
        :aria-label="$t('operations.close')"
        @click="$parent.close()"
      ></button>
    </header>
    <section class="modal-card-body rules">
      <b-tabs v-model="activeTab" class="setting-tabs" :animated="false">
        <b-tab-item
          :label="$t('settingTabs.general')"
          icon="shield-check-outline"
        >
          <fieldset class="novice-mode-field">
            <legend class="novice-mode-field__title">
              {{ $t("setting.noviceMode") }}
            </legend>
            <b-checkbox v-model="novice" :native-value="true">
              {{ $t("setting.noviceModeDesc") }}
            </b-checkbox>
          </fieldset>

          <b-field label-position="on-border" class="with-icon-alert">
            <template slot="label">
              {{ $t("setting.transparentProxy") }}
              <b-tooltip
                type="is-dark"
                :label="$t('setting.messages.transparentProxy')"
                multilined
                position="is-right"
              >
                <b-icon
                  size="is-small"
                  icon="help-circle-outline"
                  class="setting-help-icon"
                />
              </b-tooltip>
            </template>
            <b-select v-model="transparent" expanded>
              <option value="close">{{ $t("setting.options.off") }}</option>
              <option value="proxy">
                {{ $t("setting.options.on") }}:
                {{ $t("setting.options.global") }}
              </option>
              <option value="whitelist">
                {{ $t("setting.options.on") }}:
                {{ $t("setting.options.whitelistCn") }}
              </option>
              <option value="gfwlist">
                {{ $t("setting.options.on") }}:
                {{ $t("setting.options.gfwlist") }}
              </option>
              <option value="pac">
                {{ $t("setting.options.on") }}:
                {{ $t("setting.options.sameAsPacMode") }}
              </option>
            </b-select>
            <b-checkbox-button
              v-show="!lite && !novice"
              v-model="ipforward"
              :native-value="true"
              style="position: relative; left: -1px"
            >
              {{ $t("setting.ipForwardOn") }}
            </b-checkbox-button>
            <b-checkbox-button
              v-model="portSharing"
              :native-value="true"
              style="position: relative; left: -1px"
            >
              {{ $t("setting.portSharingOn") }}
            </b-checkbox-button>
          </b-field>

          <b-field
            v-show="transparent !== 'close' && !novice"
            label-position="on-border"
          >
            <template slot="label">
              {{ $t("setting.transparentType") }}
              <b-tooltip
                type="is-dark"
                multilined
                :label="$t('setting.messages.transparentType')"
                position="is-right"
              >
                <b-icon
                  size="is-small"
                  icon="help-circle-outline"
                  class="setting-help-icon"
                />
              </b-tooltip>
            </template>
            <b-select v-model="transparentType" expanded>
              <option v-if="!lite && os === 'linux'" value="redirect">
                redirect
              </option>
              <option v-if="!lite && os === 'linux'" value="tproxy">
                tproxy
              </option>
              <option v-if="!lite" value="tun" :disabled="!tinytunSupported">
                tun (TinyTun){{
                  !tinytunSupported
                    ? " — " + $t("setting.options.notIntegrated")
                    : ""
                }}
              </option>
              <option
                v-if="!(isRoot && (os === 'linux' || os === 'darwin'))"
                value="system_proxy"
              >
                system proxy
              </option>
            </b-select>

            <template v-if="transparentType == 'tproxy'">
              <b-button
                class="va-attached-btn"
                @click="handleClickTproxyWhiteIpGroups"
              >
                {{ $t("operations.tproxyWhiteIpGroups") }}
              </b-button>
            </template>

            <template v-if="transparentType === 'tun' && tinytunSupported">
              <b-tooltip
                type="is-dark"
                multilined
                :label="$t('setting.messages.tunAutoRoute')"
                position="is-top"
              >
                <b-checkbox-button
                  v-model="tunAutoRoute"
                  :native-value="true"
                  style="position: relative; left: -1px"
                >
                  {{ $t("setting.tunAutoRoute") }}
                </b-checkbox-button>
              </b-tooltip>
              <b-button
                v-if="!tunAutoRoute"
                class="va-attached-btn"
                @click="handleClickTunRouteScript"
              >
                {{ $t("operations.configureTunRouteScript") }}
              </b-button>
            </template>
          </b-field>

          <b-field
            v-show="
              transparent !== 'close' &&
              !novice &&
              (transparentType === 'tproxy' || transparentType === 'redirect')
            "
            label-position="on-border"
          >
            <template slot="label">
              {{ $t("setting.tproxyExcludedInterfaces") }}
              <b-tooltip
                type="is-dark"
                multilined
                :label="$t('setting.messages.tproxyExcludedInterfaces')"
                position="is-right"
              >
                <b-icon
                  size="is-small"
                  icon="help-circle-outline"
                  class="setting-help-icon"
                />
              </b-tooltip>
            </template>
            <b-input
              v-model="tproxyExcludedInterfaces"
              expanded
              placeholder="docker*, veth*, wg*, ppp*, br-*"
            />
          </b-field>

          <b-field
            v-show="
              transparent !== 'close' &&
              !novice &&
              transparentType === 'tun' &&
              tinytunSupported
            "
            label-position="on-border"
          >
            <template slot="label">
              {{ $t("setting.tunBypassInterfaces") }}
            </template>
            <div
              style="
                width: 100%;
                display: flex;
                gap: 0.5rem;
                align-items: center;
                flex-wrap: wrap;
              "
            >
              <b-dropdown
                v-model="tunBypassInterfacesList"
                multiple
                scrollable
                max-height="260"
                :disabled="
                  availableInterfaces.filter((i) => !i.isLoopback).length === 0
                "
                style="flex-shrink: 0"
              >
                <template #trigger>
                  <b-button
                    icon-right="menu-down"
                    style="min-width: 160px; justify-content: space-between"
                  >
                    <span
                      v-if="tunBypassInterfacesList.length === 0"
                      class="muted-placeholder"
                    >
                      {{ $t("setting.tunBypassSelectPlaceholder") }}
                    </span>
                    <span v-else>
                      {{
                        $t("setting.tunBypassSelected", {
                          n: tunBypassInterfacesList.length,
                        })
                      }}
                    </span>
                  </b-button>
                </template>
                <b-dropdown-item
                  v-for="iface in availableInterfaces.filter(
                    (i) => !i.isLoopback
                  )"
                  :key="iface.name"
                  :value="iface.name"
                >
                  <div>
                    <span style="font-weight: 500">{{ iface.name }}</span>
                    <div
                      v-if="iface.addrs && iface.addrs.length"
                      class="iface-addrs"
                    >
                      {{ iface.addrs.join(", ") }}
                    </div>
                  </div>
                </b-dropdown-item>
              </b-dropdown>
              <b-input
                v-model="tunBypassCustom"
                expanded
                :placeholder="$t('setting.tunBypassCustomPlaceholder')"
                style="flex: 1; min-width: 180px"
              />
            </div>
          </b-field>

          <b-field
            v-show="
              transparent !== 'close' &&
              !novice &&
              transparentType === 'tun' &&
              tinytunSupported &&
              os === 'linux'
            "
            :label="$t('setting.tunProcessBackend')"
            label-position="on-border"
          >
            <template slot="label">
              {{ $t("setting.tunProcessBackend") }}
              <b-tooltip
                type="is-dark"
                multilined
                :label="$t('setting.messages.tunProcessBackend')"
                position="is-right"
              >
                <b-icon
                  size="is-small"
                  icon="help-circle-outline"
                  class="setting-help-icon"
                />
              </b-tooltip>
            </template>
            <b-select v-model="tunProcessBackend" expanded>
              <option value="">
                {{ $t("setting.options.tunBackendTun") }}
              </option>
              <option value="ebpf">
                {{ $t("setting.options.tunBackendEbpf") }}
              </option>
            </b-select>
          </b-field>

          <b-field
            v-show="
              transparent !== 'close' &&
              !novice &&
              transparentType === 'tun' &&
              tinytunSupported
            "
            label-position="on-border"
          >
            <template slot="label">
              {{ $t("setting.tunExcludeProcesses") }}
              <b-tooltip
                type="is-dark"
                multilined
                :label="$t('setting.messages.tunExcludeProcesses')"
                position="is-right"
              >
                <b-icon
                  size="is-small"
                  icon="help-circle-outline"
                  class="setting-help-icon"
                />
              </b-tooltip>
            </template>
            <b-input
              :value="tunExcludeProcesses"
              readonly
              expanded
              :placeholder="$t('tinytun.processExclude.placeholder')"
            />
            <b-button
              class="va-attached-btn"
              @click="handleClickTunExcludeProcesses"
            >
              {{ $t("operations.configure") }}
            </b-button>
          </b-field>
        </b-tab-item>

        <b-tab-item :label="$t('settingTabs.routing')" icon="routes">
          <b-field label-position="on-border">
            <template slot="label">
              {{ $t("setting.pacMode") }}
              <b-tooltip
                type="is-dark"
                :label="$t('setting.messages.pacMode')"
                multilined
                position="is-right"
              >
                <b-icon
                  size="is-small"
                  icon="help-circle-outline"
                  class="setting-help-icon"
                />
              </b-tooltip>
            </template>
            <b-select v-model="pacMode" expanded style="flex-shrink: 0">
              <option value="whitelist">
                {{ $t("setting.options.whitelistCn") }}
              </option>
              <option value="gfwlist">
                {{ $t("setting.options.gfwlist") }}
              </option>
              <option value="routingA">RoutingA</option>
            </b-select>
            <template v-if="pacMode === 'custom'">
              <b-button
                class="va-attached-btn"
                @click="handleClickRoutingRules"
              >
                {{ $t("operations.configure") }}
              </b-button>
            </template>
            <template v-if="pacMode === 'routingA'">
              <b-button
                class="va-attached-btn"
                @click="handleClickConfigureRoutingA"
              >
                {{ $t("operations.configure") }}
              </b-button>
            </template>
          </b-field>

          <b-field label-position="on-border">
            <template slot="label">
              {{ $t("setting.inboundSniffing") }}
              <b-tooltip
                type="is-dark"
                :label="$t('setting.messages.inboundSniffing')"
                multilined
                position="is-right"
              >
                <b-icon
                  size="is-small"
                  icon="help-circle-outline"
                  class="setting-help-icon"
                />
              </b-tooltip>
            </template>
            <b-select v-model="inboundSniffing" expanded>
              <option value="disable">{{ $t("setting.options.off") }}</option>
              <option value="http,tls">Http + TLS</option>
              <option value="http,tls,quic">Http + TLS + Quic</option>
            </b-select>
            <template v-if="inboundSniffing != 'disable'">
              <b-button
                class="va-attached-btn va-attached-btn--middle"
                @click="handleClickDomainsExcluded"
              >
                {{ $t("operations.domainsExcluded") }}
              </b-button>
              <b-checkbox-button
                v-model="routeOnly"
                :native-value="true"
                style="position: relative; left: -1px"
              >
                RouteOnly
              </b-checkbox-button>
            </template>
          </b-field>

          <div
            v-if="effectiveRoutePolicy"
            class="setting-policy"
            :dir="$i18n.locale === 'fa' ? 'rtl' : undefined"
          >
            <b-field :label="$t('setting.transparentPolicy')">
              <b-select
                v-model="transparentRouteOnly"
                expanded
                :aria-label="$t('setting.transparentPolicy')"
                :disabled="effectiveRoutePolicy === 'disabled'"
              >
                <option value="inherit">{{ $t("setting.inherit") }}</option>
                <option value="routeOnly">{{ $t("setting.routeOnly") }}</option>
                <option value="override">{{ $t("setting.override") }}</option>
              </b-select>
            </b-field>
            <p class="help" aria-live="polite">
              {{ $t("setting.policy_" + effectiveRoutePolicy) }}
            </p>
          </div>

          <div
            v-if="
              os === 'linux' && !lite && !novice && preserveResolvConf !== null
            "
            class="setting-policy"
            :dir="$i18n.locale === 'fa' ? 'rtl' : undefined"
          >
            <b-checkbox v-model="preserveResolvConf">
              {{ $t("setting.preserveResolver") }}
            </b-checkbox>
            <p class="help">{{ $t("setting.resolverHint") }}</p>
            <p
              v-if="resolverMessage"
              class="help"
              :class="{
                'has-text-danger': resolverWarning(systemResolverStatus),
              }"
              role="status"
            >
              {{ resolverMessage }}
            </p>
          </div>

          <b-field label-position="on-border">
            <template slot="label">
              TCPFastOpen
              <b-tooltip
                type="is-dark"
                :label="$t('setting.messages.tcpFastOpen')"
                multilined
                position="is-right"
              >
                <b-icon
                  size="is-small"
                  icon="help-circle-outline"
                  class="setting-help-icon"
                />
              </b-tooltip>
            </template>
            <b-select v-model="tcpFastOpen" expanded>
              <option value="default">
                {{ $t("setting.options.default") }}
              </option>
              <option value="yes">{{ $t("setting.options.on") }}</option>
              <option value="no">{{ $t("setting.options.off") }}</option>
            </b-select>
          </b-field>

          <b-field label-position="on-border" class="with-icon-alert">
            <template slot="label">
              {{ $t("setting.mux") }}
              <b-tooltip
                type="is-dark"
                :label="$t('setting.messages.mux')"
                multilined
                position="is-right"
              >
                <b-icon
                  size="is-small"
                  icon="help-circle-outline"
                  class="setting-help-icon"
                />
              </b-tooltip>
            </template>
            <b-select v-model="muxOn" expanded style="flex: 1">
              <option value="no">{{ $t("setting.options.off") }}</option>
              <option value="yes">{{ $t("setting.options.on") }}</option>
            </b-select>
            <cus-b-input
              v-if="muxOn === 'yes'"
              ref="muxinput"
              v-model="mux"
              :placeholder="$t('setting.concurrency')"
              custom-class="no-shadow"
              type="number"
              min="1"
              max="1024"
              required
              validation-icon="alert-circle-outline"
              style="flex: 1"
            />
          </b-field>

          <b-field label-position="on-border">
            <template slot="label">
              {{ $t("setting.logLevel") }}
            </template>
            <b-select v-model="logLevel" expanded>
              <option value="trace">{{ $t("setting.options.trace") }}</option>
              <option value="debug">{{ $t("setting.options.debug") }}</option>
              <option value="info">{{ $t("setting.options.info") }}</option>
              <option value="warn">{{ $t("setting.options.warn") }}</option>
              <option value="error">{{ $t("setting.options.error") }}</option>
            </b-select>
          </b-field>
        </b-tab-item>

        <b-tab-item :label="$t('settingTabs.updates')" icon="update">
          <div class="gfwlist-banner">
            <div class="gfwlist-banner__info">
              <strong>GFWList</strong>
              <span class="gfwlist-meta">
                {{ $t("common.latest") }}:
                <a
                  href="https://github.com/v2rayA/dist-v2ray-rules-dat/releases"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="is-link"
                >
                  {{ remoteGFWListVersion }}
                </a>
                · {{ $t("common.local") }}:
                <b-tooltip
                  v-if="
                    dayjs(localGFWListVersion).isAfter(
                      dayjs(remoteGFWListVersion)
                    )
                  "
                  :label="$t('setting.messages.gfwlist')"
                  position="is-bottom"
                  type="is-danger"
                  dashed
                  multilined
                  animated
                >
                  {{
                    localGFWListVersion
                      ? localGFWListVersion
                      : $t("common.none")
                  }}
                </b-tooltip>
                <span v-else>{{
                  localGFWListVersion ? localGFWListVersion : $t("common.none")
                }}</span>
              </span>
            </div>
            <b-button
              size="is-small"
              type="is-primary"
              outlined
              icon-left="sync"
              @click="handleClickUpdateGFWList"
            >
              {{ $t("operations.update") }}
            </b-button>
          </div>

          <b-field
            v-show="pacMode === 'gfwlist' || transparent === 'gfwlist'"
            :label="$t('setting.autoUpdateGfwlist')"
            label-position="on-border"
          >
            <b-select v-model="pacAutoUpdateMode" expanded>
              <option value="none">{{ $t("setting.options.off") }}</option>
              <option value="auto_update">
                {{ $t("setting.options.updateGfwlistWhenStart") }}
              </option>
              <option value="auto_update_at_intervals">
                {{ $t("setting.options.updateGfwlistAtIntervals") }}
              </option>
            </b-select>
            <cus-b-input
              v-if="pacAutoUpdateMode === 'auto_update_at_intervals'"
              ref="autoUpdatePacInput"
              v-model="pacAutoUpdateIntervalHour"
              custom-class="no-shadow"
              type="number"
              min="1"
              required
              validation-icon="alert-circle-outline"
              style="flex: 1"
            />
          </b-field>

          <b-field
            :label="$t('setting.autoUpdateSub')"
            label-position="on-border"
          >
            <b-select v-model="subscriptionAutoUpdateMode" expanded>
              <option value="none">{{ $t("setting.options.off") }}</option>
              <option value="auto_update">
                {{ $t("setting.options.updateSubWhenStart") }}
              </option>
              <option value="auto_update_at_intervals">
                {{ $t("setting.options.updateSubAtIntervals") }}
              </option>
            </b-select>
            <cus-b-input
              v-if="subscriptionAutoUpdateMode === 'auto_update_at_intervals'"
              ref="autoUpdateSubInput"
              v-model="subscriptionAutoUpdateIntervalHour"
              custom-class="no-shadow"
              type="number"
              min="1"
              required
              validation-icon="alert-circle-outline"
              style="flex: 1"
            />
          </b-field>

          <b-field
            :label="$t('setting.preferModeWhenUpdate')"
            label-position="on-border"
          >
            <b-select v-model="proxyModeWhenSubscribe" expanded>
              <option value="direct">
                {{
                  transparent === "close" || lite
                    ? $t("setting.options.direct")
                    : $t("setting.options.dependTransparentMode")
                }}
              </option>
              <option value="proxy">{{ $t("setting.options.global") }}</option>
              <option value="pac">{{ $t("setting.options.pac") }}</option>
            </b-select>
          </b-field>
        </b-tab-item>

        <b-tab-item :label="$t('settingTabs.tools')" icon="tune-variant">
          <p class="setting-tools-desc">{{ $t("settingTabs.toolsDesc") }}</p>
          <div class="setting-tools-grid">
            <button
              type="button"
              class="setting-tool-tile"
              @click="$emit('clickPorts')"
            >
              <i
                class="mdi mdi-lan-connect setting-tool-tile__icon"
                aria-hidden="true"
              ></i>
              <span>{{ $t("customAddressPort.title") }}</span>
            </button>
            <button
              type="button"
              class="setting-tool-tile"
              @click="handleClickDnsSetting"
            >
              <i
                class="mdi mdi-dns-outline setting-tool-tile__icon"
                aria-hidden="true"
              ></i>
              <span>{{ $t("dns.title") }}</span>
            </button>
            <button
              type="button"
              class="setting-tool-tile"
              @click="handleClickRoutingRules"
            >
              <i
                class="mdi mdi-directions-fork setting-tool-tile__icon"
                aria-hidden="true"
              ></i>
              <span>{{ $t("routingRules.title") }}</span>
            </button>
            <button
              type="button"
              class="setting-tool-tile"
              @click="handleClickBackup"
            >
              <i
                class="mdi mdi-backup-restore setting-tool-tile__icon"
                aria-hidden="true"
              ></i>
              <span>{{ $t("backup.title") }}</span>
            </button>
            <button
              type="button"
              class="setting-tool-tile"
              @click="handleClickDiagnose"
            >
              <i
                class="mdi mdi-stethoscope setting-tool-tile__icon"
                aria-hidden="true"
              ></i>
              <span>{{ $t("diagnose.title") }}</span>
            </button>
            <button
              type="button"
              class="setting-tool-tile"
              @click="handleClickNotice"
            >
              <i
                class="mdi mdi-bell-outline setting-tool-tile__icon"
                aria-hidden="true"
              ></i>
              <span>
                {{ $t("notice.title") }}
                <b-tag
                  v-if="unreadNotices > 0"
                  type="is-danger"
                  size="is-small"
                  rounded
                  style="margin-left: 4px"
                >
                  {{ unreadNotices }}
                </b-tag>
              </span>
            </button>
          </div>
        </b-tab-item>

        <b-tab-item
          :label="$t('settingTabs.appearance')"
          icon="palette-outline"
        >
          <AppearancePanel show-reset />
        </b-tab-item>
      </b-tabs>
    </section>
    <footer class="modal-card-foot modal-setting-footer">
      <div class="modal-setting-footer__primary">
        <button class="button" type="button" @click="$parent.close()">
          {{ $t("operations.cancel") }}
        </button>
        <button
          class="button is-primary"
          :class="{ 'is-loading': submitting }"
          :disabled="!settingLoaded || submitting"
          @click="handleClickSubmit"
        >
          {{ $t("operations.saveApply") }}
        </button>
      </div>
    </footer>
  </div>
</template>

<script>
import { handleResponse } from "@/assets/js/utils";
import dayjs from "dayjs";
import ModalCustomRoutingA from "@/components/modalCustomRoutingA";
import modalDomainsExcluded from "@/components/modalDomainsExcluded";
import modalTproxyWhiteIpGroups from "@/components/modalTproxyWhiteIpGroups";
import modalUpdateGfwList from "@/components/modalUpdateGfwList";
import modalTinyTunRouteScript from "@/components/modalTinyTunRouteScript";
import modalTinyTunExcludeProcesses from "@/components/modalTinyTunExcludeProcesses";
import CusBInput from "./input/Input.vue";
import { parseURL, toInt } from "@/assets/js/utils";
import BButton from "buefy/src/components/button/Button";
import BSelect from "buefy/src/components/select/Select";
import BCheckboxButton from "buefy/src/components/checkbox/CheckboxButton";
import modalDnsSetting from "./modalDnsSetting";
import modalBackup from "./modalBackup";
import openRoutingRules from "./openRoutingRules";
import modalDiagnose from "./modalDiagnose";
import modalNotice from "./modalNotice";
import AppearancePanel from "./appearancePanel";
import axios from "../plugins/axios";
import {
  changedSettings,
  readSettingsForm,
  resolverWarning,
  transparentPolicy,
} from "@/assets/js/settingChanges.mjs";
import { waitingConnected } from "@/assets/js/networkInspect";

export default {
  name: "ModalSetting",
  components: { BCheckboxButton, BSelect, BButton, CusBInput, AppearancePanel },
  data: () => ({
    activeTab: 0,
    novice: false,
    proxyModeWhenSubscribe: "direct",
    unreadNotices: 0,
    tcpFastOpen: "default",
    logLevel: "info",
    muxOn: "no",
    mux: "8",
    transparent: "close",
    transparentType: "tproxy",
    ipforward: false,
    portSharing: false,
    dnsForceMode: false,
    routeOnly: false,
    transparentRouteOnly: null,
    preserveResolvConf: null,
    systemResolverStatus: "",
    resolverFailure: null,
    tproxyExcludedInterfaces: "",
    tunAutoRoute: true,
    tunBypassInterfaces: "",
    tunBypassInterfacesList: [],
    tunBypassCustom: "",
    settingLoaded: false,
    savedRuleEdit: false,
    pendingRuleChanges: false,
    availableInterfaces: [],
    submitting: false,
    tunRouteShellType: "",
    tunRouteShellPath: "",
    tunSetupScript: "",
    tunTeardownScript: "",
    tunProcessBackend: "",
    tunExcludeProcesses: "",
    pacAutoUpdateMode: "none",
    pacAutoUpdateIntervalHour: 0,
    subscriptionAutoUpdateMode: "none",
    subscriptionAutoUpdateIntervalHour: 0,
    inboundSniffing: "no",
    customSiteDAT: {},
    pacMode: "whitelist",
    showClockPicker: true,
    serverListMode: "noSubscription",
    remoteGFWListVersion: "checking...",
    localGFWListVersion: "checking...",
    os: "",
    isRoot: false,
    tinytunSupported: false,
  }),
  computed: {
    effectiveRoutePolicy() {
      return transparentPolicy(this);
    },
    resolverMessage() {
      const status = this.systemResolverStatus;
      if (status === "recoveryFailed" && this.resolverFailure) {
        const failure = this.resolverFailure;
        const parts = [this.$t("setting.resolver_recoveryFailed")];
        if (typeof failure.preserveResolvConf === "boolean")
          parts.push(
            this.$t(
              failure.preserveResolvConf
                ? "setting.resolverSavedOn"
                : "setting.resolverSavedOff"
            )
          );
        if (
          ["running", "stopped", "paused", "unknown"].includes(
            failure.coreState
          )
        )
          parts.push(this.$t("updates.core_" + failure.coreState));
        return parts.join(" ");
      }
      if (
        resolverWarning(status) ||
        ["managed", "released", "external"].includes(status)
      )
        return this.$t("setting.resolver_" + status);
      return "";
    },
    tunBypassInterfacesComputed: {
      get() {
        const parts = [];
        if (this.tunBypassInterfacesList.length > 0) {
          parts.push(...this.tunBypassInterfacesList);
        }
        if (this.tunBypassCustom.trim()) {
          parts.push(
            ...this.tunBypassCustom
              .split(",")
              .map((s) => s.trim())
              .filter((s) => s.length > 0)
          );
        }
        return [...new Set(parts)].join(",");
      },
      set(val) {
        const parts = val
          ? val
              .split(",")
              .map((s) => s.trim())
              .filter((s) => s.length > 0)
          : [];
        const known = (this.availableInterfaces || []).map((i) => i.name);
        this.tunBypassInterfacesList = parts.filter((p) => known.includes(p));
        this.tunBypassCustom = parts
          .filter((p) => !known.includes(p))
          .join(",");
      },
    },
    lite() {
      return (
        window.localStorage["lite"] && parseInt(window.localStorage["lite"]) > 0
      );
    },
    dockerMode() {
      return window.localStorage["docker"] === "true";
    },
    v2rayaPort() {
      let U = parseURL(apiRoot);
      let port = U.port;
      if (!port) {
        port =
          U.protocol === "http" ? "80" : U.protocol === "https" ? "443" : "";
      }
      return toInt(port);
    },
  },
  watch: {
    transparentType(val) {
      if (val === "tun" && this.tinytunSupported) {
        this.fetchNetworkInterfaces();
      }
    },
    tinytunSupported(val) {
      if (val && this.transparentType === "tun") {
        this.fetchNetworkInterfaces();
      }
    },
  },
  created() {
    this.getSettingData();
    this.loadUnreadNotices();
  },
  methods: {
    resolverWarning,
    loadUnreadNotices() {
      this.$axios({ url: apiRoot + "/notices", method: "get" }).then((res) => {
        if (res.data && res.data.code === "SUCCESS" && res.data.data) {
          this.unreadNotices = res.data.data.unread || 0;
        }
      });
    },
    handleClickRoutingRules() {
      openRoutingRules(this);
    },
    handleClickBackup() {
      this.$buefy.modal.open({
        parent: this,
        component: modalBackup,
        hasModalCard: true,
        canCancel: true,
      });
    },
    handleClickDiagnose() {
      this.$buefy.modal.open({
        parent: this,
        component: modalDiagnose,
        hasModalCard: true,
        canCancel: true,
      });
    },
    handleClickNotice() {
      this.$buefy.modal.open({
        parent: this,
        component: modalNotice,
        hasModalCard: true,
        canCancel: true,
        events: {
          read: () => {
            this.loadUnreadNotices();
            this.$emit("notices-read");
          },
        },
      });
    },
    dayjs() {
      return dayjs.apply(this, arguments);
    },
    fetchNetworkInterfaces() {
      this.$axios({ url: apiRoot + "/networkInterfaces" })
        .then((res) => {
          if (res.data && res.data.data && res.data.data.interfaces) {
            const currentVal = this.settingLoaded
              ? this.tunBypassInterfacesComputed
              : this.tunBypassInterfaces || "";
            this.availableInterfaces = res.data.data.interfaces;
            if (currentVal || this.settingLoaded) {
              this.tunBypassInterfacesComputed = currentVal;
            }
          }
        })
        .catch(() => {});
    },
    refreshGFWListVersion() {
      this.$axios({
        url: apiRoot + "/setting",
      })
        .then((res) => {
          if (res.data && res.data.code === "SUCCESS" && res.data.data) {
            this.localGFWListVersion = res.data.data.localGFWListVersion;
          }
        })
        .catch(() => {});
    },
    getSettingData() {
      this.$axios({
        url: apiRoot + "/remoteGFWListVersion",
      })
        .then((res) => {
          handleResponse(res, this, () => {
            this.remoteGFWListVersion = res.data.data.remoteGFWListVersion;
          });
        })
        .catch(() => {});
      this.$axios({
        url: apiRoot + "/setting",
      })
        .then((res) => {
          handleResponse(res, this, () => {
            Object.assign(this, res.data.data.setting);
            delete res.data.data["setting"];
            Object.assign(this, res.data.data);
            this.tunBypassInterfacesComputed = this.tunBypassInterfaces || "";
            this.subscriptionAutoUpdateTime = new Date(
              this.subscriptionAutoUpdateTime
            );
            this.pacAutoUpdateTime = new Date(this.pacAutoUpdateTime);
            // Get OS and isRoot info from version API
            this.$axios({
              url: apiRoot + "/version",
            })
              .then((versionRes) => {
                if (versionRes.data && versionRes.data.data) {
                  this.os = versionRes.data.data.os || "";
                  this.isRoot = versionRes.data.data.isRoot || false;
                  this.tinytunSupported =
                    versionRes.data.data.tinytunSupported || false;
                }
                if (this.transparentType === "tun" && this.tinytunSupported) {
                  this.fetchNetworkInterfaces();
                }
              })
              .catch(() => {});
            if (this.lite) {
              this.transparentType = "system_proxy";
            }
            this._initialSettings = readSettingsForm(this);
            this.settingLoaded = true;
          });
        })
        .catch(() => {});
    },
    requestUpdateSetting(changes) {
      if (!this.settingLoaded || this.submitting) return;
      this.submitting = true;
      let loading = this.$buefy.loading.open();
      const cancelSource = axios.CancelToken.source();
      const request = this.$axios({
        url: apiRoot + "/setting",
        method: "patch",
        data: changes,
        cancelToken: cancelSource.token,
      })
        .then((res) => {
          const status = res.data.data?.systemResolverStatus;
          if (res.data.code === "FAIL" && status === "recoveryFailed") {
            this.systemResolverStatus = status;
            this.resolverFailure = res.data.data;
            this.$buefy.toast.open({
              message: this.$t("setting.resolver_recoveryFailed"),
              type: "is-danger",
              position: "is-top",
              queue: false,
            });
            return;
          }
          handleResponse(res, this, () => {
            const warning = resolverWarning(status);
            this.$buefy.toast.open({
              message: warning
                ? this.$t("setting.resolver_" + status)
                : this.$t("common.success"),
              type: warning ? "is-warning" : "is-success",
              position: "is-top",
              queue: false,
            });
            this.$emit("novice-change", res.data.data?.novice ?? this.novice);
            this.$emit("settings-updated");
            this.$parent.close();
          });
          if (
            res.data.code !== "SUCCESS" &&
            res.data.message &&
            res.data.message.indexOf("invalid config") >= 0
          ) {
            // FIXME: tricky
            this.$parent.$parent.runningState.status = "stopped";
            this.$parent.$parent.runningState.running =
              this.$t("common.notRunning");
          }
        })
        .catch((err) => {
          if (axios.isCancel(err)) {
            return;
          }
          this.$buefy.toast.open({
            message:
              err?.response?.data?.message ||
              err?.message ||
              this.$t("common.fail"),
            type: "is-warning",
            position: "is-top",
            queue: false,
            duration: 5000,
          });
        })
        .finally(() => {
          this.submitting = false;
          loading.close();
        });
      waitingConnected(request, 3 * 1000, cancelSource.cancel);
    },
    handleClickSubmit() {
      if (!this.settingLoaded || this.submitting) return;
      if (
        this.muxOn === "yes" &&
        this.$refs.muxinput &&
        !this.$refs.muxinput.checkHtml5Validity()
      ) {
        this.activeTab = 1;
        return;
      }
      if (
        this.subscriptionAutoUpdateMode === "auto_update_at_intervals" &&
        this.$refs.autoUpdateSubInput &&
        !this.$refs.autoUpdateSubInput.checkHtml5Validity()
      ) {
        this.activeTab = 2;
        return;
      }
      if (
        (this.pacMode === "gfwlist" || this.transparent === "gfwlist") &&
        this.pacAutoUpdateMode === "auto_update_at_intervals" &&
        this.$refs.autoUpdatePacInput &&
        !this.$refs.autoUpdatePacInput.checkHtml5Validity()
      ) {
        this.activeTab = 2;
        return;
      }
      const changes = changedSettings(
        this._initialSettings,
        readSettingsForm(this)
      );
      if (
        this.systemResolverStatus === "recoveryFailed" &&
        this.preserveResolvConf
      )
        changes.preserveResolvConf = true;
      if (Object.keys(changes).length || this.savedRuleEdit) {
        this.requestUpdateSetting(changes);
      } else if (this.pendingRuleChanges) {
        // An editor can save rules before the main dialog is closed without applying.
        this.$buefy.dialog.confirm({
          message: this.$t("setting.applyPendingRules"),
          confirmText: this.$t("operations.saveApply"),
          cancelText: this.$t("operations.close"),
          onConfirm: () => this.requestUpdateSetting(changes),
          onCancel: () => this.$parent.close(),
        });
      } else {
        // AppearancePanel has already saved this browser's preferences locally.
        this.$parent.close();
      }
    },
    onRuleSaved() {
      this.savedRuleEdit = true;
    },
    handleClickConfigureRoutingA() {
      this.$buefy.modal.open({
        parent: this,
        component: ModalCustomRoutingA,
        events: { saved: this.onRuleSaved },
        hasModalCard: true,
        canCancel: true,
      });
    },
    handleClickUpdateGFWList() {
      this.$buefy.modal.open({
        events: {
          close: () => {
            this.refreshGFWListVersion();
          },
        },
        parent: this,
        component: modalUpdateGfwList,
        hasModalCard: true,
        canCancel: true,
      });
    },
    handleClickTproxyWhiteIpGroups() {
      this.$buefy.modal.open({
        parent: this,
        component: modalTproxyWhiteIpGroups,
        events: { saved: this.onRuleSaved },
        hasModalCard: true,
        canCancel: true,
      });
    },
    handleClickDomainsExcluded() {
      this.$buefy.modal.open({
        parent: this,
        component: modalDomainsExcluded,
        events: { saved: this.onRuleSaved },
        hasModalCard: true,
        canCancel: true,
      });
    },
    handleClickDnsSetting() {
      this.$buefy.modal.open({
        parent: this,
        component: modalDnsSetting,
        hasModalCard: true,
        canCancel: true,
      });
    },
    handleClickTunRouteScript() {
      this.$buefy.modal.open({
        parent: this,
        component: modalTinyTunRouteScript,
        hasModalCard: true,
        canCancel: true,
        props: {
          os: this.os,
          shellType: this.tunRouteShellType,
          shellPath: this.tunRouteShellPath,
          setupScript: this.tunSetupScript,
          teardownScript: this.tunTeardownScript,
        },
        events: {
          save: (data) => {
            this.tunRouteShellType = data.shellType;
            this.tunRouteShellPath = data.shellPath;
            this.tunSetupScript = data.setupScript;
            this.tunTeardownScript = data.teardownScript;
          },
        },
      });
    },
    handleClickTunExcludeProcesses() {
      this.$buefy.modal.open({
        parent: this,
        component: modalTinyTunExcludeProcesses,
        hasModalCard: true,
        canCancel: true,
        props: {
          excludeProcesses: this.tunExcludeProcesses,
        },
        events: {
          save: (data) => {
            this.tunExcludeProcesses = data.excludeProcesses;
          },
        },
      });
    },
  },
};
</script>

<style lang="scss">
.modal-setting > .rules {
  min-height: 320px;
  max-height: 68vh;
  overflow-x: hidden;
  overflow-y: auto;
}

.flex-end {
  justify-content: flex-end !important;
}

.setting-policy {
  text-align: start;
  margin-bottom: 1rem;
  overflow-wrap: anywhere;

  .field {
    margin-bottom: 0.25rem;
  }

  .help {
    color: var(--va-text-muted);
    line-height: 1.5;
  }
}

.setting-help-icon {
  position: relative;
  top: 2px;
  right: 3px;
  font-weight: normal;
}

.setting-tabs .tab-content {
  padding: 1rem 0 0.25rem !important;
  overflow: visible;
}

.gfwlist-banner {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.8rem 1rem;
  margin-bottom: 1.1rem;
  border-radius: var(--va-radius-sm);
  background: var(--va-surface-subtle);
  border: 1px solid var(--va-border);
}

.gfwlist-banner__info {
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
}

.gfwlist-meta {
  font-size: 0.84rem;
  color: var(--va-text-muted);
}

.muted-placeholder {
  color: var(--va-text-subtle);
}

.iface-addrs {
  font-size: 0.8em;
  color: var(--va-text-muted);
  margin-top: 1px;
}

.setting-tools-desc {
  font-size: 0.86rem;
  color: var(--va-text-muted);
  margin-bottom: 0.9rem;
}

.setting-tools-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 0.7rem;
}

.setting-tool-tile {
  appearance: none;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.5rem;
  padding: 0.95rem 1rem;
  border-radius: var(--va-radius-md);
  border: 1px solid var(--va-border);
  background: var(--va-surface-subtle);
  color: var(--va-text);
  font: inherit;
  font-size: 0.88rem;
  font-weight: 600;
  text-align: left;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease,
    color 0.15s ease;

  &:hover {
    border-color: var(--va-primary);
    background: var(--va-primary-soft);
    color: var(--va-primary);
  }
}

.setting-tool-tile__icon {
  font-size: 1.45rem;
  color: var(--va-primary);
  line-height: 1;
}

.modal-setting .no-shadow {
  box-shadow: none !important;
}

.modal-setting .with-icon-alert {
  p.help {
    position: absolute;
    bottom: -18px;
    right: 0;
  }

  .icon-alert {
    font-size: 18px;
  }
}

.modal-setting .control:first-of-type:not(:last-of-type) .select select {
  border-radius: 6px 0 0 6px !important;
}

.modal-setting {
  width: 780px;
  max-width: 95vw !important;
  max-height: calc(100vh - 2rem);
  margin: auto;

  .novice-mode-field {
    min-width: 0;
    margin: 0 0 1.25rem;
    padding: 0.65rem 0.9rem 0.8rem;
    border: 1px solid var(--va-border);
    border-radius: var(--va-radius-sm);
    background: var(--va-surface-subtle);
  }

  .novice-mode-field__title {
    padding: 0 0.35rem;
    font-size: 0.75rem;
    font-weight: 600;
    line-height: 1.2;
    color: var(--va-text-muted);
  }

  .b-checkbox.checkbox {
    margin-right: 0;
  }
}

.modal-setting-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end !important;
  gap: 0.5rem;

  .button {
    margin: 0 !important;
  }
}

.modal-setting-footer__primary {
  display: flex;
  flex: 0 0 auto;
  gap: 0.5rem;
  margin-left: auto;
}

@media screen and (max-width: 640px) {
  .modal-setting {
    width: calc(100vw - 1rem);
    max-width: calc(100vw - 1rem) !important;
    max-height: calc(100vh - 1rem);
  }

  .modal-setting > .rules {
    min-height: 14rem;
    max-height: 70vh;
  }

  .setting-tools-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .modal-setting .modal-card-head,
  .modal-setting .modal-card-body,
  .modal-setting .modal-card-foot {
    padding: 0.85rem;
  }

  .modal-setting-footer__primary {
    width: 100%;
    justify-content: flex-end;
  }
}
</style>
