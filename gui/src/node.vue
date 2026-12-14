<template>
  <section id="node-section" class="node-section container hero">
    <b-sidebar
      :open.sync="showSidebar"
      type="is-light"
      :fullheight="true"
      :overlay="true"
      :right="true"
      class="node-status-sidebar"
      :can-cancel="['escape', 'outside']"
    >
      <div class="sidebar-drawer-head">
        <div>
          <p class="sidebar-drawer-title">
            {{ $t("nodeFilter.connectedNodesTitle") }}
          </p>
          <p class="sidebar-drawer-hint">{{ $t("nodeFilter.locateHint") }}</p>
        </div>
        <button
          type="button"
          class="delete"
          :aria-label="$t('operations.close')"
          @click="showSidebar = false"
        ></button>
      </div>
      <div class="sidebar-drawer-body">
        <div v-if="!connectedServerInfo.length" class="va-empty-state">
          {{ $t("common.empty") }}
        </div>
        <b-message
          v-for="v of connectedServerInfo"
          :key="connectedServerKey(v.which)"
          :closable="false"
          size="is-small"
          :type="
            v.info.alive
              ? v.selected
                ? 'is-primary'
                : 'is-success'
              : v.info.alive === null
              ? 'is-light'
              : 'is-danger'
          "
          @click.native="handleClickConnectedServer(v.which)"
        >
          <template #header>
            <div class="node-status-card__header">
              <span class="node-status-card__title">
                {{ formatServerName(v.info) }}
                <span
                  v-if="v.info.subscription_name"
                  class="node-status-card__subscription"
                >
                  [{{ v.info.subscription_name }}]
                </span>
              </span>
              <span
                v-if="formatOutboundLabel(v.which)"
                class="node-status-card__group"
              >
                {{ formatOutboundLabel(v.which) }}
              </span>
            </div>
          </template>
          <div v-if="v.showContent" class="node-status-card__body">
            <p>{{ $t("server.protocol") }}: {{ v.info.net }}</p>
            <p v-if="v.info.delay && v.info.delay < 99999">
              {{ $t("server.latency") }}: {{ v.info.delay }}ms
            </p>
            <p v-if="!v.info.alive && v.info.last_seen_time">
              {{ $t("server.lastSeenTime") }}:
              {{ v.info.last_seen_time | unix2datetime }}
            </p>
            <p v-if="v.info.last_try_time">
              {{ $t("server.lastTryTime") }}:
              {{ v.info.last_try_time | unix2datetime }}
            </p>
          </div>
        </b-message>
      </div>
    </b-sidebar>
    <b-message
      v-if="ready && coreVersionValid === false"
      type="is-danger"
      size="is-small"
      :closable="false"
      class="core-version-error"
    >
      <i class="mdi mdi-alert-circle-outline" aria-hidden="true" />
      {{ $t("version.coreVersionMismatch", { err: coreVersionErr || "" }) }}
    </b-message>
    <div v-if="ready" class="hero-body">
      <slot />
      <SubscriptionUpdates
        ref="subscriptionJobs"
        :subscriptions="tableData.subscriptions"
        @busy="updatingBatch = $event"
        @refresh="syncLatestNodeOverview(true)"
      />
      <div
        v-if="checkedRows.length > 0 || latencyCancel"
        id="toolbar"
        class="batch-toolbar"
        :class="{ 'float-toolbar': overHeight }"
      >
        <span class="batch-toolbar__count">
          {{ $t("nodeFilter.selectedCount", { count: checkedRows.length }) }}
        </span>
        <div class="batch-toolbar__actions">
          <b-button
            v-if="isCheckedRowsPingable()"
            size="is-small"
            icon-left="clipboard-check-outline"
            @click="reviewNodes"
            >{{ $t("checks.title") }}</b-button
          >
          <b-button
            v-if="selectedSourceIDs.length"
            size="is-small"
            type="is-info"
            icon-left="update"
            :disabled="updatingBatch"
            @click="$refs.subscriptionJobs.start(selectedSourceIDs)"
          >
            {{ $t("updates.start") }}
          </b-button>
          <b-button
            v-if="selectedSourceIDs.length"
            size="is-small"
            type="is-info"
            outlined
            icon-left="speedometer"
            :disabled="updatingBatch"
            @click="$refs.subscriptionJobs.start(selectedSourceIDs, 'changed')"
          >
            {{ $t("updates.changedProbes") }}
          </b-button>
          <b-button
            v-if="selectedSourceIDs.length"
            size="is-small"
            type="is-primary"
            icon-left="earth"
            @click="openRegionGroups"
            >{{ $t("regions.title") }}</b-button
          >
          <div
            v-if="
              isCheckedRowsConnectable() &&
              (hasUnconnectedCheckedRows || showGroupSplitDropdown)
            "
            class="node-connect-split"
            :class="{ 'is-split': showGroupSplitDropdown }"
          >
            <b-button
              size="is-small"
              type="is-primary"
              class="node-connect-split__main"
              icon-left="link-variant"
              :title="
                $t('nodeFilter.batchConnectTitle', {
                  group: (outbound || 'proxy').toUpperCase(),
                })
              "
              @click="handleBatchConnect(outbound || 'proxy')"
            >
              {{ $t("operations.connect") }}
            </b-button>
            <b-dropdown
              v-if="showGroupSplitDropdown"
              position="is-bottom-left"
              append-to-body
            >
              <b-button
                slot="trigger"
                size="is-small"
                type="is-primary"
                class="node-connect-split__caret"
                icon-left="menu-down"
                :title="$t('nodeFilter.batchAddToGroup')"
                :aria-label="$t('nodeFilter.batchAddToGroup')"
              />
              <b-dropdown-item
                v-for="group in outbounds"
                :key="group"
                @click="handleBatchConnect(group)"
              >
                <span
                  class="node-group-option"
                  :class="{
                    'node-group-option--active': areAllCheckedInOutbound(group),
                  }"
                >
                  <i
                    v-if="areAllCheckedInOutbound(group)"
                    class="mdi mdi-check"
                    aria-hidden="true"
                  ></i>
                  {{ group.toUpperCase() }}
                </span>
              </b-dropdown-item>
            </b-dropdown>
          </div>
          <b-button
            v-if="isCheckedRowsConnectable() && hasConnectedCheckedRows"
            size="is-small"
            type="is-warning"
            outlined
            icon-left="link-variant-off"
            :title="
              $t('nodeFilter.batchDisconnectTitle', {
                group: (outbound || 'proxy').toUpperCase(),
              })
            "
            @click="handleBatchDisconnect(outbound || 'proxy')"
          >
            {{ $t("operations.disconnect") }}
          </b-button>
          <b-button
            v-if="isCheckedRowsPingable()"
            size="is-small"
            type="is-info"
            icon-left="access-point-network"
            :loading="latencyTesting"
            :disabled="latencyTesting"
            @click="handleClickLatency(true)"
          >
            PING
          </b-button>
          <b-button
            v-if="isCheckedRowsPingable()"
            size="is-small"
            type="is-info"
            outlined
            icon-left="web"
            :loading="latencyTesting"
            :disabled="latencyTesting"
            @click="handleClickLatency(false)"
          >
            HTTP
          </b-button>
          <b-button
            v-if="isCheckedRowsPingable()"
            size="is-small"
            type="is-info"
            outlined
            :disabled="latencyTesting"
            :title="$t('udpTest.title')"
            @click="openUDPTest"
          >
            UDP
          </b-button>
          <b-button
            v-if="isCheckedRowsPingable() && checkedRows.length === 1"
            size="is-small"
            type="is-info"
            outlined
            :disabled="latencyTesting"
            @click="openExitIP"
          >
            {{ $t("exitIP.title") }}
          </b-button>
          <b-button
            v-if="latencyCancel"
            size="is-small"
            @click="latencyCancel.cancel()"
          >
            {{ $t("operations.cancel") }}
          </b-button>
          <b-dropdown
            v-if="isCheckedRowsExportable()"
            aria-role="list"
            position="is-bottom-left"
          >
            <template #trigger>
              <b-button
                size="is-small"
                icon-left="export-variant"
                icon-right="menu-down"
              >
                {{ $t("operations.export") }}
              </b-button>
            </template>
            <b-dropdown-item
              aria-role="listitem"
              @click="handleClickExportSelected('copy')"
            >
              {{ $t("operations.copySelected") }}
            </b-dropdown-item>
            <b-dropdown-item
              aria-role="listitem"
              @click="handleClickExportSelected('download')"
            >
              {{ $t("operations.downloadTxt") }}
            </b-dropdown-item>
          </b-dropdown>
          <b-button
            v-if="isCheckedRowsDeletable()"
            size="is-small"
            type="is-danger"
            outlined
            icon-left="delete-outline"
            :loading="deletingSelected"
            :disabled="deletingSelected"
            @click="handleClickDelete"
          >
            {{ $t("operations.delete") }}
          </b-button>
          <b-button size="is-small" type="is-text" @click="checkedRows = []">
            {{ $t("nodeFilter.clearSelection") }}
          </b-button>
        </div>
      </div>

      <div
        v-if="!tableData.subscriptions.length && !tableData.servers.length"
        class="onboarding-card"
      >
        <div class="onboarding-card__header">
          <i
            class="mdi mdi-rocket-launch-outline onboarding-card__icon"
            aria-hidden="true"
          ></i>
          <div>
            <h2 class="onboarding-card__title">{{ $t("welcome.title") }}</h2>
            <p class="onboarding-card__subtitle">
              {{ $t("welcome.messages.0") }}
            </p>
          </div>
        </div>
        <div class="onboarding-steps">
          <div class="onboarding-step">
            <strong>{{ $t("onboarding.step1Title") }}</strong>
            <p>{{ $t("onboarding.step1Desc") }}</p>
          </div>
          <div class="onboarding-step">
            <strong>{{ $t("onboarding.step2Title") }}</strong>
            <p>{{ $t("onboarding.step2Desc") }}</p>
          </div>
          <div class="onboarding-step">
            <strong>{{ $t("onboarding.step3Title") }}</strong>
            <p>{{ $t("onboarding.step3Desc") }}</p>
          </div>
        </div>
        <div class="onboarding-card__actions">
          <b-button
            type="is-primary"
            icon-left="import"
            @click="handleClickImport"
          >
            {{ $t("operations.import") }}
          </b-button>
          <b-button icon-left="file-plus-outline" @click="handleClickCreate">
            {{ $t("operations.create") }}
          </b-button>
        </div>
      </div>

      <div
        v-if="tableData.subscriptions.length || tableData.servers.length"
        class="node-surface"
      >
        <div class="node-action-bar">
          <div class="node-action-bar__left">
            <b-button
              size="is-small"
              type="is-primary"
              icon-left="import"
              @click="handleClickImport"
            >
              {{ $t("operations.import") }}
            </b-button>
            <b-button
              size="is-small"
              icon-left="file-plus-outline"
              @click="handleClickCreate"
            >
              {{ $t("operations.create") }}
            </b-button>
            <b-button
              v-if="tab > 0 && !checkedRows.length"
              size="is-small"
              icon-left="clipboard-check-outline"
              @click="reviewNodes"
              >{{ $t("checks.title") }}</b-button
            >
          </div>
          <div class="node-action-bar__right">
            <b-input
              v-if="tab === 0"
              v-model="subSearch"
              size="is-small"
              icon="magnify"
              :icon-right="subSearch ? 'close-circle' : ''"
              :icon-right-clickable="!!subSearch"
              :placeholder="$t('nodeFilter.searchSubPlaceholder')"
              class="node-search-input"
              @icon-right-click="subSearch = ''"
            />
            <template v-else>
              <b-input
                v-model="nodeSearch"
                size="is-small"
                icon="magnify"
                :icon-right="nodeSearch ? 'close-circle' : ''"
                :icon-right-clickable="!!nodeSearch"
                :placeholder="$t('nodeFilter.searchPlaceholder')"
                class="node-search-input"
                @icon-right-click="nodeSearch = ''"
              />
              <div class="node-quick-filters">
                <button
                  type="button"
                  class="va-chip"
                  :class="{ 'is-selected': quickFilter === 'all' }"
                  @click="quickFilter = 'all'"
                >
                  {{ $t("nodeFilter.all") }}
                </button>
                <button
                  type="button"
                  class="va-chip"
                  :class="{ 'is-selected': quickFilter === 'connected' }"
                  @click="quickFilter = 'connected'"
                >
                  {{ $t("nodeFilter.connected") }}
                </button>
                <button
                  v-if="tab >= 2"
                  type="button"
                  class="va-chip"
                  :class="{ 'is-selected': quickFilter === 'fav' }"
                  @click="quickFilter = 'fav'"
                >
                  <i class="mdi mdi-heart" aria-hidden="true"></i>
                  {{ $t("nodeFilter.favorites") }}
                </button>
              </div>
              <b-select
                v-if="currentTabProtocols.length > 1"
                v-model="protocolFilter"
                size="is-small"
                class="node-protocol-select"
              >
                <option value="">{{ $t("nodeFilter.allProtocols") }}</option>
                <option
                  v-for="proto in currentTabProtocols"
                  :key="proto"
                  :value="proto"
                >
                  {{ proto }}
                </option>
              </b-select>
              <b-checkbox
                v-if="tab >= 2 && hasDisabledInCurrentSub"
                v-model="hideDisabled"
                size="is-small"
                class="hide-disabled-toggle"
              >
                {{ $t("nodeFilter.hideDisabled") }}
              </b-checkbox>
            </template>
          </div>
        </div>

        <b-tabs
          v-model="tab"
          position="is-centered"
          class="main-tabs"
          @input="handleTabsChange"
        >
          <b-tab-item>
            <template #header>
              <span>SUBSCRIPTION</span>
              <span class="tab-count">{{
                tableData.subscriptions.length
              }}</span>
            </template>
            <b-field
              :label="`SUBSCRIPTION (${filteredSubscriptions.length}/${tableData.subscriptions.length})`"
            >
              <b-table
                :data="filteredSubscriptions"
                custom-row-key="rowKey"
                :checked-rows.sync="checkedRows"
                default-sort="id"
                checkable
                hoverable
              >
                <b-table-column
                  v-slot="props"
                  field="id"
                  label="ID"
                  numeric
                  sortable
                >
                  {{ props.row.id }}
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="host"
                  :label="$t('subscription.host')"
                  sortable
                >
                  {{ props.row.host }}
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="remarks"
                  :label="$t('subscription.remarks')"
                  sortable
                >
                  {{ props.row.remarks }}
                  <details
                    v-if="props.row.extra && props.row.extra.announce"
                    :key="props.row.address"
                    class="subscription-announcement"
                    @click.stop
                  >
                    <summary>{{ $t("subscription.announcement") }}</summary>
                    <p>{{ props.row.extra.announce }}</p>
                  </details>
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="status"
                  :label="$t('subscription.timeLastUpdate')"
                  width="260"
                  sortable
                >
                  {{ props.row.status }}
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  :label="$t('subscription.numberServers')"
                  centered
                  numeric
                  sortable
                  :custom-sort="sortNumberServers"
                >
                  {{ props.row.servers.length }}
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  :label="$t('subscription.traffic')"
                  width="200"
                >
                  <div
                    v-if="
                      props.row.extra &&
                      (props.row.extra.total > 0 || props.row.extra.expire > 0)
                    "
                    class="traffic-column"
                  >
                    <div v-if="props.row.extra.total > 0" class="traffic-meter">
                      <p class="traffic-line">
                        <span>
                          {{
                            formatBytes(
                              props.row.extra.upload + props.row.extra.download
                            )
                          }}
                          /
                          {{ formatBytes(props.row.extra.total) }}
                        </span>
                        <span class="traffic-pct"
                          >{{ trafficPercent(props.row.extra) }}%</span
                        >
                      </p>
                      <div class="traffic-bar">
                        <div
                          class="traffic-bar__fill"
                          :class="trafficBarClass(props.row.extra)"
                          :style="{
                            width: trafficPercent(props.row.extra) + '%',
                          }"
                        ></div>
                      </div>
                    </div>
                    <p
                      v-if="props.row.extra.expire > 0"
                      :class="expireClass(props.row.extra.expire)"
                      :title="$t('subscription.expire')"
                    >
                      {{ formatDate(props.row.extra.expire) }}
                    </p>
                  </div>
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  :label="$t('operations.name')"
                  width="300"
                >
                  <div class="operate-box">
                    <b-button
                      size="is-small"
                      icon-left="sync"
                      outlined
                      type="is-warning"
                      :loading="!!updatingSubscriptions[props.row.id]"
                      :disabled="!!updatingSubscriptions[props.row.id]"
                      @click="handleClickUpdateSubscription(props.row)"
                    >
                      {{ $t("operations.update") }}
                    </b-button>
                    <b-button
                      size="is-small"
                      icon-left="pencil"
                      outlined
                      type="is-info"
                      @click="handleClickModifySubscription(props.row)"
                    >
                      {{ $t("operations.modify") }}
                    </b-button>
                    <b-button
                      size="is-small"
                      icon-left="share-variant"
                      outlined
                      type="is-success"
                      @click="handleClickShare(props.row)"
                    >
                      {{ $t("operations.share") }}
                    </b-button>
                  </div>
                </b-table-column>
              </b-table>
            </b-field>
          </b-tab-item>
          <b-tab-item>
            <template #header>
              <span
                v-if="connectedServerInTab['server']"
                class="tab-connected-dot"
                aria-hidden="true"
              ></span>
              <span>SERVER</span>
              <span class="tab-count">{{ tableData.servers.length }}</span>
            </template>
            <b-field
              :label="`SERVER (${filteredServers.length}/${tableData.servers.length})`"
            >
              <b-table
                :paginated="filteredServers.length > 100"
                per-page="100"
                :current-page.sync="currentPage.servers"
                :data="filteredServers"
                custom-row-key="rowKey"
                :checked-rows.sync="checkedRows"
                :row-class="
                  (row) =>
                    isConnectedInCurrent(row, undefined)
                      ? 'is-connected-node-row'
                      : ''
                "
                checkable
                hoverable
                default-sort="id"
              >
                <template #empty>
                  <div class="va-empty-state">
                    <p>{{ $t("nodeFilter.noMatches") }}</p>
                    <b-button
                      v-if="hasActiveFilters"
                      size="is-small"
                      style="margin-top: 0.5rem"
                      @click="resetFilters"
                    >
                      {{ $t("nodeFilter.resetFilters") }}
                    </b-button>
                  </div>
                </template>
                <b-table-column
                  v-slot="props"
                  field="id"
                  label="ID"
                  numeric
                  sortable
                  width="64"
                >
                  {{ props.row.id }}
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="name"
                  :label="$t('server.name')"
                  sortable
                >
                  <div class="node-name-cell">
                    <span class="node-name-text">{{ props.row.name }}</span>
                    <span
                      v-for="group in nodeOutboundGroups(props.row, undefined)"
                      :key="group"
                      class="node-group-badge"
                    >
                      {{ group.toUpperCase() }}
                    </span>
                  </div>
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="address"
                  :label="$t('server.address')"
                  sortable
                >
                  <p
                    class="address-column code-font"
                    :title="props.row.address"
                  >
                    {{ props.row.address }}
                  </p>
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="net"
                  :label="$t('server.protocol')"
                  sortable
                >
                  <span
                    class="protocol-pill"
                    :class="protocolBadgeClass(props.row.net)"
                  >
                    {{ props.row.net }}
                  </span>
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="pingLatency"
                  :label="$t('server.latency')"
                  class="ping-latency"
                  sortable
                  :custom-sort="sortping"
                >
                  <span
                    class="latency-column latency-pill"
                    :class="latencyClass(props.row.pingLatency)"
                    :title="latencyDescription(props.row)"
                  >
                    <span
                      v-if="
                        props.row.pingLatency &&
                        props.row.pingLatency !== 'testing...'
                      "
                      class="latency-dot"
                      aria-hidden="true"
                    ></span>
                    <i
                      v-else-if="props.row.pingLatency === 'testing...'"
                      class="mdi mdi-loading mdi-spin"
                      aria-hidden="true"
                    ></i>
                    <span>{{ props.row.pingLatency || "—" }}</span>
                    <i
                      v-if="
                        props.row.pingLatency &&
                        !props.row.latencyMeta &&
                        props.row.pingLatency !== 'testing...'
                      "
                      class="mdi mdi-history"
                      :aria-label="$t('latency.history')"
                    ></i>
                  </span>
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  :label="$t('operations.name')"
                  sortable
                  :custom-sort="sortConnections"
                  width="225"
                >
                  <div class="operate-box">
                    <div
                      class="node-connect-split"
                      :class="{ 'is-split': showGroupSplitDropdown }"
                    >
                      <b-button
                        size="is-small"
                        class="node-connect-split__main"
                        :icon-left="
                          isConnectedInCurrent(props.row, undefined)
                            ? 'link-variant-off'
                            : 'link-variant'
                        "
                        :outlined="!isConnectedInCurrent(props.row, undefined)"
                        :type="
                          isConnectedInCurrent(props.row, undefined)
                            ? 'is-warning'
                            : 'is-primary'
                        "
                        @click="handleClickAboutConnection(props.row)"
                      >
                        {{
                          isConnectedInCurrent(props.row, undefined)
                            ? $t("operations.disconnect")
                            : $t("operations.connect")
                        }}
                      </b-button>
                      <b-dropdown
                        v-if="showGroupSplitDropdown"
                        position="is-bottom-left"
                        append-to-body
                      >
                        <b-button
                          slot="trigger"
                          size="is-small"
                          class="node-connect-split__caret"
                          :type="
                            isConnectedInCurrent(props.row, undefined)
                              ? 'is-warning'
                              : 'is-primary'
                          "
                          :outlined="
                            !isConnectedInCurrent(props.row, undefined)
                          "
                          icon-left="menu-down"
                          :title="$t('operations.addTo')"
                          :aria-label="$t('operations.addTo')"
                        />
                        <b-dropdown-item
                          v-for="group in outbounds"
                          :key="group"
                          @click="
                            toggleNodeInGroup(props.row, undefined, group)
                          "
                        >
                          <span
                            class="node-group-option"
                            :class="{
                              'node-group-option--active': isNodeInOutbound(
                                props.row,
                                undefined,
                                group
                              ),
                            }"
                          >
                            <i
                              v-if="
                                isNodeInOutbound(props.row, undefined, group)
                              "
                              class="mdi mdi-check"
                              aria-hidden="true"
                            ></i>
                            {{ group.toUpperCase() }}
                          </span>
                        </b-dropdown-item>
                      </b-dropdown>
                    </div>
                    <b-button
                      size="is-small"
                      icon-left="pencil-outline"
                      type="is-light"
                      :title="$t('operations.modify')"
                      :aria-label="$t('operations.modify')"
                      @click="handleClickModifyServer(props.row)"
                    />
                    <b-button
                      size="is-small"
                      icon-left="share-variant-outline"
                      type="is-light"
                      :title="$t('operations.share')"
                      :aria-label="$t('operations.share')"
                      @click="handleClickShare(props.row)"
                    />
                  </div>
                </b-table-column>
              </b-table>
            </b-field>
          </b-tab-item>
          <b-tab-item
            v-for="(sub, subi) of tableData.subscriptions"
            :key="sub.id"
          >
            <template #header>
              <span
                v-if="connectedServerInTab['subscriptionServer'][subi]"
                class="tab-connected-dot"
                aria-hidden="true"
              ></span>
              <span>{{
                (sub.remarks && sub.remarks.toUpperCase()) ||
                sub.host.toUpperCase()
              }}</span>
              <span class="tab-count">{{ sub.servers.length }}</span>
            </template>
            <b-field
              v-if="tab === subi + 2"
              :label="`${sub.host.toUpperCase()} (${
                getFilteredSubServers(sub, subi).length
              }/${sub.servers.length}${sub.info ? ') (' : ''}${sub.info})`"
            >
              <b-table
                :paginated="getFilteredSubServers(sub, subi).length > 100"
                :current-page.sync="currentPage[sub.id]"
                per-page="100"
                :data="getFilteredSubServers(sub, subi)"
                custom-row-key="rowKey"
                :checked-rows.sync="checkedRows"
                :row-class="
                  (row) =>
                    [
                      row.disabled ? 'is-disabled-node-row' : '',
                      isConnectedInCurrent(row, subi)
                        ? 'is-connected-node-row'
                        : '',
                    ]
                      .filter(Boolean)
                      .join(' ')
                "
                checkable
                hoverable
                default-sort="id"
              >
                <template #empty>
                  <div class="va-empty-state">
                    <p>{{ $t("nodeFilter.noMatches") }}</p>
                    <b-button
                      v-if="hasActiveFilters"
                      size="is-small"
                      style="margin-top: 0.5rem"
                      @click="resetFilters"
                    >
                      {{ $t("nodeFilter.resetFilters") }}
                    </b-button>
                  </div>
                </template>
                <b-table-column
                  v-slot="props"
                  field="id"
                  label="ID"
                  numeric
                  sortable
                  width="64"
                >
                  {{ props.row.id }}
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="name"
                  :label="$t('server.name')"
                  sortable
                >
                  <div class="node-name-cell">
                    <span class="node-name-text">{{ props.row.name }}</span>
                    <span
                      v-if="props.row.retained"
                      class="node-retained-badge"
                      :title="$t('nodeFilter.retainedHint')"
                    >
                      {{ $t("nodeFilter.retainedTag") }}
                    </span>
                    <span v-if="props.row.disabled" class="node-disabled-badge">
                      {{ $t("nodeFilter.disabledTag") }}
                    </span>
                    <span
                      v-for="group in nodeOutboundGroups(props.row, subi)"
                      :key="group"
                      class="node-group-badge"
                    >
                      {{ group.toUpperCase() }}
                    </span>
                  </div>
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="address"
                  :label="$t('server.address')"
                  sortable
                >
                  <p
                    class="address-column code-font"
                    :title="props.row.address"
                  >
                    {{ props.row.address }}
                  </p>
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="net"
                  :label="$t('server.protocol')"
                  sortable
                >
                  <span
                    class="protocol-pill"
                    :class="protocolBadgeClass(props.row.net)"
                  >
                    {{ props.row.net }}
                  </span>
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  field="pingLatency"
                  :label="$t('server.latency')"
                  class="ping-latency"
                  sortable
                  :custom-sort="sortping"
                >
                  <span
                    class="latency-column latency-pill"
                    :class="latencyClass(props.row.pingLatency)"
                    :title="latencyDescription(props.row)"
                  >
                    <span
                      v-if="
                        props.row.pingLatency &&
                        props.row.pingLatency !== 'testing...'
                      "
                      class="latency-dot"
                      aria-hidden="true"
                    ></span>
                    <i
                      v-else-if="props.row.pingLatency === 'testing...'"
                      class="mdi mdi-loading mdi-spin"
                      aria-hidden="true"
                    ></i>
                    <span>{{ props.row.pingLatency || "—" }}</span>
                    <i
                      v-if="
                        props.row.pingLatency &&
                        !props.row.latencyMeta &&
                        props.row.pingLatency !== 'testing...'
                      "
                      class="mdi mdi-history"
                      :aria-label="$t('latency.history')"
                    ></i>
                  </span>
                </b-table-column>
                <b-table-column
                  v-slot="props"
                  :label="$t('operations.name')"
                  sortable
                  :custom-sort="sortConnections"
                  width="220"
                >
                  <div class="operate-box">
                    <div
                      class="node-connect-split"
                      :class="{ 'is-split': showGroupSplitDropdown }"
                    >
                      <b-button
                        size="is-small"
                        class="node-connect-split__main"
                        :icon-left="
                          isConnectedInCurrent(props.row, subi)
                            ? 'link-variant-off'
                            : 'link-variant'
                        "
                        :outlined="!isConnectedInCurrent(props.row, subi)"
                        :type="
                          isConnectedInCurrent(props.row, subi)
                            ? 'is-warning'
                            : 'is-primary'
                        "
                        @click="handleClickAboutConnection(props.row, subi)"
                      >
                        {{
                          isConnectedInCurrent(props.row, subi)
                            ? $t("operations.disconnect")
                            : $t("operations.connect")
                        }}
                      </b-button>
                      <b-dropdown
                        v-if="showGroupSplitDropdown"
                        position="is-bottom-left"
                        append-to-body
                      >
                        <b-button
                          slot="trigger"
                          size="is-small"
                          class="node-connect-split__caret"
                          :type="
                            isConnectedInCurrent(props.row, subi)
                              ? 'is-warning'
                              : 'is-primary'
                          "
                          :outlined="!isConnectedInCurrent(props.row, subi)"
                          icon-left="menu-down"
                          :title="$t('operations.addTo')"
                          :aria-label="$t('operations.addTo')"
                        />
                        <b-dropdown-item
                          v-for="group in outbounds"
                          :key="group"
                          @click="toggleNodeInGroup(props.row, subi, group)"
                        >
                          <span
                            class="node-group-option"
                            :class="{
                              'node-group-option--active': isNodeInOutbound(
                                props.row,
                                subi,
                                group
                              ),
                            }"
                          >
                            <i
                              v-if="isNodeInOutbound(props.row, subi, group)"
                              class="mdi mdi-check"
                              aria-hidden="true"
                            ></i>
                            {{ group.toUpperCase() }}
                          </span>
                        </b-dropdown-item>
                      </b-dropdown>
                    </div>

                    <b-button
                      size="is-small"
                      :type="props.row.fav ? 'is-warning' : 'is-light'"
                      :outlined="props.row.fav"
                      :title="
                        props.row.fav
                          ? $t('operations.unfavNode')
                          : $t('operations.favNode')
                      "
                      :aria-label="
                        props.row.fav
                          ? $t('operations.unfavNode')
                          : $t('operations.favNode')
                      "
                      :aria-pressed="props.row.fav ? 'true' : 'false'"
                      @click="toggleNodeFav(props.row, subi)"
                    >
                      <i
                        :class="
                          props.row.fav
                            ? 'mdi mdi-heart'
                            : 'mdi mdi-heart-outline'
                        "
                        aria-hidden="true"
                      ></i>
                    </b-button>

                    <b-dropdown
                      position="is-bottom-left"
                      append-to-body
                      aria-role="menu"
                    >
                      <template #trigger>
                        <b-button
                          size="is-small"
                          type="is-light"
                          icon-left="dots-horizontal"
                          :title="$t('nodeFilter.moreActions')"
                          :aria-label="$t('nodeFilter.moreActions')"
                        />
                      </template>
                      <b-dropdown-item
                        aria-role="menuitem"
                        @click="handleClickViewServer(props.row, subi)"
                      >
                        <i
                          class="mdi mdi-eye-outline node-action-icon"
                          aria-hidden="true"
                        ></i>
                        {{ $t("operations.view") }}
                      </b-dropdown-item>
                      <b-dropdown-item
                        aria-role="menuitem"
                        @click="handleClickShare(props.row, subi)"
                      >
                        <i
                          class="mdi mdi-share-variant-outline node-action-icon"
                          aria-hidden="true"
                        ></i>
                        {{ $t("operations.share") }}
                      </b-dropdown-item>
                      <b-dropdown-item
                        aria-role="menuitem"
                        @click="toggleNodeDisabled(props.row, subi)"
                      >
                        <i
                          :class="
                            props.row.disabled
                              ? 'mdi mdi-check-circle-outline'
                              : 'mdi mdi-cancel'
                          "
                          class="node-action-icon"
                          aria-hidden="true"
                        ></i>
                        {{
                          props.row.disabled
                            ? $t("operations.enableNode")
                            : $t("operations.disableNode")
                        }}
                      </b-dropdown-item>
                      <hr class="dropdown-divider" />
                      <b-dropdown-item
                        aria-role="menuitem"
                        class="is-danger-menu-item"
                        @click="removeNodeWithMemory(props.row, subi)"
                      >
                        <i
                          class="mdi mdi-delete-outline node-action-icon"
                          aria-hidden="true"
                        ></i>
                        {{ $t("operations.removeNodeWithMemoryShort") }}
                      </b-dropdown-item>
                    </b-dropdown>
                  </div>
                </b-table-column>
              </b-table>
            </b-field>
          </b-tab-item>
        </b-tabs>
      </div>
    </div>
    <b-loading v-else :is-full-page="true" :active="true">
      <i class="mdi mdi-loading mdi-spin" aria-hidden="true" />
    </b-loading>
    <b-modal
      :active.sync="showModalServer"
      has-modal-card
      trap-focus
      aria-role="dialog"
      aria-modal
    >
      <ModalServer
        v-if="showModalServer"
        :which="which"
        :readonly="modalServerReadOnly"
        @submit="handleModalServerSubmit"
        @stale="
          showModalServer = false;
          reviewStale();
        "
      />
    </b-modal>
    <b-modal
      :active.sync="showModalSubscription"
      has-modal-card
      trap-focus
      aria-role="dialog"
      aria-modal
    >
      <ModalSubscription
        v-if="showModalSubscription"
        :which="which"
        @submit="handleModalSubscriptionSubmit"
      />
    </b-modal>
    <b-modal
      :active.sync="showModalImport"
      has-modal-card
      trap-focus
      aria-role="dialog"
      aria-modal
      :can-cancel="!importBusy"
    >
      <modal-import
        v-if="showModalImport"
        @busy="importBusy = $event"
        @imported="syncLatestNodeOverview()"
        @close="showModalImport = false"
      />
    </b-modal>
  </section>
</template>

<script>
import { locateServer, handleResponse } from "@/assets/js/utils";
import { prepareNodeRows } from "@/assets/js/nodeRows.mjs";
import { applyObservation } from "@/assets/js/outboundStatus.mjs";
import CONST from "@/assets/js/const";
import SubscriptionUpdates from "@/components/subscriptionUpdates";
import modalConnections from "@/components/modalConnections";
import modalDetectRule from "@/components/modalDetectRule";
import ModalSharing from "@/components/modalSharing";
import ModalPickProxyGroup from "@/components/modalPickProxyGroup";
import { waitingConnected } from "@/assets/js/networkInspect";
import axios from "@/plugins/axios";
import dayjs from "dayjs";

function lazyDialog(load) {
  return () => ({
    component: load(),
    loading: { render: (h) => h("b-loading", { props: { active: true } }) },
    error: {
      render(h) {
        return h(
          "div",
          { class: "notification is-danger", attrs: { role: "alert" } },
          this.$t("common.dialogLoadError")
        );
      },
    },
    timeout: 30000,
  });
}

export default {
  name: "NodeManager",
  components: {
    SubscriptionUpdates,
    ModalSubscription: lazyDialog(() =>
      import("@/components/modalSubcription")
    ),
    ModalServer: lazyDialog(() => import("@/components/modalServer")),
    ModalImport: lazyDialog(() => import("@/components/modalImport")),
  },
  filters: {
    unix2datetime(x) {
      x = dayjs.unix(x);
      let now = dayjs();
      if (localStorage["_lang"] === "zh") {
        now = now.locale("zh-cn");
      } else if (localStorage["_lang"] === "en") {
        now = now.locale("en");
      }
      return now.to(x);
    },
  },
  props: {
    outbound: {
      type: String,
      default: "proxy",
    },
    outbounds: {
      type: Array,
      default() {
        return ["proxy"];
      },
    },
    outboundStrategy: { type: String, default: "leastping" },
    observatory: {
      type: Object,
      default() {
        return null;
      },
    },
    loadBalanceValid: {
      type: Boolean,
      default: false,
    },
  },
  data() {
    return {
      enterReducedSidebar: false,
      showSidebar: false,
      novice: false,
      importBusy: false,
      showModalImport: false,
      currentPage: { servers: 1, subscriptions: 1 },
      nodeSearch: "",
      subSearch: "",
      quickFilter: "all",
      protocolFilter: "",
      hideDisabled: false,
      tableData: {
        servers: [],
        subscriptions: [],
        connectedServer: [],
      },
      checkedRows: [],
      ready: false,
      tab: 0,
      runningState: {
        status: "checking",
        running: this.$t("common.checkRunning"),
        networkPaused: false,
        connectedServer: null,
        outboundToServerName: {},
      },
      showModalServer: false,
      which: null,
      modalServerReadOnly: false,
      showModalSubscription: false,
      connectedServerInTab: {
        subscriptionServer: Array(100),
        server: false,
      },
      connectedServerInfo: [],
      overHeight: false,
      scrollTimer: null,
      loadTouchTimer: null,
      windowScrollHandler: null,
      coreVersionValid: true,
      coreVersionErr: "",
      latencyTesting: false,
      latencyCancel: null,
      disconnecting: false,
      deletingSelected: false,
      updatingSubscriptions: {},
      updatingBatch: false,
    };
  },
  computed: {
    showGroupSplitDropdown() {
      return (
        this.loadBalanceValid &&
        Array.isArray(this.outbounds) &&
        this.outbounds.length > 1
      );
    },
    filteredSubscriptions() {
      const q = (this.subSearch || "").trim().toLowerCase();
      if (!q) return this.tableData.subscriptions;
      return this.tableData.subscriptions.filter(
        (sub) =>
          (sub.host || "").toLowerCase().includes(q) ||
          (sub.remarks || "").toLowerCase().includes(q)
      );
    },
    filteredServers() {
      return this.filterNodeList(this.tableData.servers, undefined);
    },
    currentTabProtocols() {
      let list = [];
      if (this.tab === 1) {
        list = this.tableData.servers || [];
      } else if (this.tab >= 2) {
        const sub = this.tableData.subscriptions[this.tab - 2];
        list = sub ? sub.servers || [] : [];
      }
      const set = new Set();
      for (const row of list) {
        if (row.net) set.add(row.net);
      }
      return Array.from(set).sort();
    },
    hasDisabledInCurrentSub() {
      if (this.tab < 2) return false;
      const sub = this.tableData.subscriptions[this.tab - 2];
      return !!(sub && (sub.servers || []).some((s) => s.disabled));
    },
    hasActiveFilters() {
      return !!(
        this.nodeSearch.trim() ||
        this.quickFilter !== "all" ||
        this.protocolFilter ||
        this.hideDisabled
      );
    },
    selectedSourceIDs() {
      if (
        !this.checkedRows.length ||
        !this.checkedRows.every(
          (row) =>
            row._type === CONST.SubscriptionType &&
            row.sourceID &&
            this.getTouchFromCheckedRow(row)
        )
      )
        return [];
      return this.checkedRows.map((row) => row.sourceID);
    },
    connectableCheckedTouches() {
      return this.checkedRows
        .filter(
          (x) =>
            x &&
            (x._type === CONST.ServerType ||
              x._type === CONST.SubscriptionServerType)
        )
        .map((row) => this.getTouchFromCheckedRow(row))
        .filter(Boolean);
    },
    hasConnectedCheckedRows() {
      const group = this.outbound || "proxy";
      return this.connectableCheckedTouches.some((t) =>
        this.isNodeInOutbound({ id: t.id, _type: t._type }, t.sub, group)
      );
    },
    hasUnconnectedCheckedRows() {
      const group = this.outbound || "proxy";
      return this.connectableCheckedTouches.some(
        (t) =>
          !this.isNodeInOutbound({ id: t.id, _type: t._type }, t.sub, group)
      );
    },
  },
  watch: {
    tab(index) {
      this.checkedRows = [];
      if (index < 2) this.hideDisabled = false;
    },
    nodeSearch() {
      this.checkedRows = [];
      this.resetCurrentPages();
    },
    subSearch() {
      this.checkedRows = [];
      this.resetCurrentPages();
    },
    quickFilter() {
      this.checkedRows = [];
      this.resetCurrentPages();
    },
    protocolFilter() {
      this.checkedRows = [];
      this.resetCurrentPages();
    },
    hideDisabled() {
      this.checkedRows = [];
      this.resetCurrentPages();
    },
    "runningState.running"() {
      this.updateConnectView();
    },
    outbound() {
      this.updateConnectView();
    },
    tableData(x) {
      for (const sub of x.subscriptions) {
        sub.status = dayjs(sub.status)
          .tz(dayjs.tz.guess())
          .format("YYYY-MM-DD HH:mm:ss");
      }
    },
    outboundStrategy() {
      this.updateConnectView();
    },
    observatory(val) {
      applyObservation(
        this.connectedServerInfo,
        this.outbound,
        this.outboundStrategy,
        val?.body
      );
    },
  },
  created() {
    this._nodeDestroyed = false;
    this._overviewRequest = 0;
    if (localStorage["token"]) {
      this.loadNoviceMode();
    }
    this.coreVersionValid = localStorage["coreVersionValid"] !== "false";
    this.coreVersionErr = localStorage["coreVersionErr"] || "";
    if (!localStorage["token"]) return; // Not authenticated yet — skip to avoid spurious 401 modals
    const loadTouch = (retries = 3) => {
      if (this._nodeDestroyed) return;
      this.$axios({
        url: apiRoot + "/touch",
      })
        .then((res) => {
          if (this._nodeDestroyed) return;
          if (res.data && res.data.code === "SUCCESS") {
            this.refreshTableData(
              res.data.data.touch,
              res.data.data.running,
              res.data.data.networkPaused
            );
            const maxTab = 1 + (this.tableData.subscriptions?.length || 0);
            const savedTab =
              localStorage.lastNodeTab !== undefined
                ? parseInt(localStorage.lastNodeTab, 10)
                : NaN;
            if (
              !Number.isNaN(savedTab) &&
              savedTab >= 0 &&
              savedTab <= maxTab
            ) {
              this.tab = savedTab;
            } else {
              this.locateTabToConnected();
            }
            this.ready = true;
          } else if (retries > 0) {
            // Non-SUCCESS response (e.g. server busy) — retry after a short delay
            this.loadTouchTimer = setTimeout(() => {
              this.loadTouchTimer = null;
              loadTouch(retries - 1);
            }, 2000);
          } else {
            // Give up retrying; unblock the UI so the user isn't stuck on a spinner
            this.ready = true;
          }
        })
        .catch(() => {
          if (this._nodeDestroyed) return;
          // Network error (can happen during Tun route setup on Windows) — retry
          if (retries > 0) {
            this.loadTouchTimer = setTimeout(() => {
              this.loadTouchTimer = null;
              loadTouch(retries - 1);
            }, 2000);
          } else {
            this.ready = true;
          }
        });
    };
    loadTouch();
  },
  beforeDestroy() {
    this._nodeDestroyed = true;
    this.latencyCancel?.cancel();
    if (this.loadTouchTimer) {
      clearTimeout(this.loadTouchTimer);
      this.loadTouchTimer = null;
    }
    if (this.windowScrollHandler) {
      window.removeEventListener("scroll", this.windowScrollHandler);
    }
    if (this.scrollTimer) clearTimeout(this.scrollTimer);
  },
  mounted() {
    this.windowScrollHandler = (e) => {
      if (this.scrollTimer) clearTimeout(this.scrollTimer);
      this.scrollTimer = setTimeout(() => {
        this.scrollTimer = null;
        this.overHeight = e.target.scrollingElement.scrollTop > 50;
      }, 100);
    };
    window.addEventListener("scroll", this.windowScrollHandler);

    // if lastNodeTab in the local storage, set it as the current tab.
    const { lastNodeTab } = localStorage;
    if (lastNodeTab !== undefined) {
      const parsed = parseInt(lastNodeTab, 10);
      if (!Number.isNaN(parsed) && parsed >= 0) {
        this.tab = parsed;
      }
    }
  },
  methods: {
    async openExitIP() {
      const node = this.checkedRows[0];
      const which = this.getTouchFromCheckedRow(node);
      const revision = this.tableData.revision;
      if (!which) return this.syncLatestNodeOverview(true);
      const { default: component } = await import(
        "@/components/exitIPCheck.vue"
      );
      this.$buefy.modal.open({
        parent: this,
        component,
        hasModalCard: true,
        props: { which, revision, nodeName: node.name || node.net },
        events: { refresh: () => this.syncLatestNodeOverview(true) },
      });
    },
    async openUDPTest() {
      const view = this.tableData;
      const whiches = this.checkedRows
        .map((row) => this.getTouchFromCheckedRow(row))
        .filter(Boolean);
      if (whiches.length !== this.checkedRows.length)
        return this.syncLatestNodeOverview(true);
      const { default: component } = await import(
        "@/components/modalUDPTest.vue"
      );
      this.$buefy.modal.open({
        parent: this,
        component,
        hasModalCard: true,
        props: { view, whiches },
        events: { refresh: () => this.syncLatestNodeOverview(true) },
      });
    },
    async reviewNodes() {
      const view = this.tableData;
      const whiches = this.checkedRows
        .map((row) => this.getTouchFromCheckedRow(row))
        .filter(Boolean);
      if (whiches.length !== this.checkedRows.length)
        return this.syncLatestNodeOverview(true);
      const sourceID =
        whiches.length || this.tab === 1
          ? 0
          : view.subscriptions[this.tab - 2]?.sourceID;
      const { default: component } = await import(
        "@/components/modalNodeChecks.vue"
      );
      this.$buefy.modal.open({
        parent: this,
        component,
        hasModalCard: true,
        props: { view, whiches, sourceID },
        events: {
          refresh: () => this.syncLatestNodeOverview(true),
          action: ({ action, item, revision }) => {
            if (revision !== this.tableData.revision) return this.reviewStale();
            if (action === "edit")
              this.handleClickModifyServer({
                ...item.node,
                checkRevision: revision,
              });
            else this.toggleNodeDisabled(item.node, item.which.sub, revision);
          },
        },
      });
    },
    reviewStale() {
      this.$buefy.toast.open({
        message: this.$t("checks.changed"),
        type: "is-warning",
      });
      this.syncLatestNodeOverview(true);
    },
    async openRegionGroups() {
      const subscriptionIDs = this.selectedSourceIDs;
      if (!subscriptionIDs.length) return;
      const { default: component } = await import(
        "@/components/modalRegionGroups.vue"
      );
      this.$buefy.modal.open({
        parent: this,
        component,
        hasModalCard: true,
        canCancel: ["escape"],
        props: { subscriptionIDs },
        events: {
          saved: (created) => {
            this.$emit("groups-changed");
            this.syncLatestNodeOverview(true);
            this.$buefy.toast.open({
              message: this.$t("regions.created", { count: created.length }),
              type: "is-success",
            });
          },
        },
      });
    },
    toggleSidebar() {
      this.showSidebar = !this.showSidebar;
    },
    getRunningStatusKey(running, networkPaused = false) {
      if (networkPaused) return "waiting";
      return running ? "running" : "stopped";
    },
    getRunningLabel(running, networkPaused = false) {
      if (networkPaused) {
        return this.$t("common.waitingNetwork");
      }
      return running
        ? this.$t("common.isRunning")
        : this.$t("common.notRunning");
    },
    refreshStatusLabel() {
      const map = {
        running: this.$t("common.isRunning"),
        stopped: this.$t("common.notRunning"),
        waiting: this.$t("common.waitingNetwork"),
        checking: this.$t("common.checkRunning"),
      };
      this.runningState.running =
        map[this.runningState.status] || this.$t("common.checkRunning");
      this.$emit("input", this.runningState);
    },
    filterNodeList(list, subi) {
      if (!Array.isArray(list)) return [];
      const q = (this.nodeSearch || "").trim().toLowerCase();
      return list.filter((row) => {
        if (this.hideDisabled && row.disabled) return false;
        if (this.protocolFilter && row.net !== this.protocolFilter)
          return false;
        if (this.quickFilter === "fav" && !row.fav) return false;
        if (this.quickFilter === "connected") {
          const isConn = this.loadBalanceValid
            ? this.isNodeInAnyOutbound(row, subi)
            : !!row.connected;
          if (!isConn) return false;
        }
        if (q) {
          const hay = `${row.name || ""} ${row.address || ""} ${
            row.net || ""
          }`.toLowerCase();
          if (!hay.includes(q)) return false;
        }
        return true;
      });
    },
    getFilteredSubServers(sub, subi) {
      return this.filterNodeList(sub ? sub.servers : [], subi);
    },
    resetCurrentPages() {
      this.$set(this.currentPage, "servers", 1);
      this.$set(this.currentPage, "subscriptions", 1);
      if (Array.isArray(this.tableData?.subscriptions)) {
        for (const sub of this.tableData.subscriptions) {
          this.$set(this.currentPage, sub.id, 1);
        }
      }
    },
    resetFilters() {
      this.nodeSearch = "";
      this.quickFilter = "all";
      this.protocolFilter = "";
      this.hideDisabled = false;
    },
    nodeOutboundGroups(row, sub) {
      return this.connectedTouches()
        .filter((which) => this.isSameNodeTouch(row, sub, which))
        .map((which) => which.outbound || "proxy")
        .filter((v, idx, arr) => arr.indexOf(v) === idx);
    },
    latencyClass(latency) {
      if (!latency) return "latency-empty";
      if (latency === "testing...") return "latency-testing";
      if (typeof latency === "string" && latency.endsWith("ms")) {
        const ms = parseInt(latency, 10);
        if (Number.isNaN(ms)) return "latency-bad";
        if (ms < 150) return "latency-good";
        if (ms < 400) return "latency-warn";
        return "latency-bad";
      }
      return "latency-bad";
    },
    protocolBadgeClass(net) {
      const p = String(net || "").toLowerCase();
      if (!p) return "proto-other";
      if (p.includes("vless") || p.includes("vmess")) return "proto-v2";
      if (p.includes("trojan")) return "proto-trojan";
      if (
        p.includes("hysteria") ||
        p.includes("hy2") ||
        p.includes("tuic") ||
        p.includes("juicity") ||
        p.includes("anytls")
      ) {
        return "proto-quic";
      }
      if (
        p.includes("shadowsocks") ||
        p.startsWith("ss") ||
        p.includes("ssr")
      ) {
        return "proto-ss";
      }
      if (p.includes("wireguard") || p === "wg") return "proto-wg";
      return "proto-other";
    },
    trafficPercent(extra) {
      if (!extra || !extra.total || extra.total <= 0) return 0;
      const used = (extra.upload || 0) + (extra.download || 0);
      return Math.max(0, Math.min(100, Math.round((used / extra.total) * 100)));
    },
    trafficBarClass(extra) {
      const pct = this.trafficPercent(extra);
      if (pct >= 90) return "is-danger";
      if (pct >= 75) return "is-warning";
      return "is-good";
    },
    connectedServerKey(which = {}) {
      const parts = [
        which._type || "unknown",
        which.sub !== undefined ? which.sub : "na",
        which.id || "0",
        which.outbound || "default",
      ];
      return parts.join("-");
    },
    formatServerName(info = {}) {
      if (info.name) {
        return info.name;
      }
      if (info.address) {
        return info.address;
      }
      return this.$t("server.name");
    },
    formatOutboundLabel(which = {}) {
      if (!which.outbound) {
        return null;
      }
      const outbound = which.outbound;
      const mapping = this.runningState.outboundToServerName
        ? this.runningState.outboundToServerName[outbound]
        : null;
      if (typeof mapping === "number") {
        return `${outbound.toUpperCase()} - ${this.$t(
          "common.loadBalance"
        )} (${mapping})`;
      }
      return outbound.toUpperCase();
    },
    refreshTableData(touch, running, networkPaused = false) {
      prepareNodeRows(touch, this._overviewRequest);
      this.checkedRows = [];
      this.tableData = touch;
      if (running !== undefined)
        this.applyConnectionState({ touch, running, networkPaused });
      else this.updateConnectView();
    },
    applyConnectionState({ touch, running, networkPaused = false }) {
      // A late response can describe positions from an entirely different
      // subscription order. Let the next full overview reconcile that case.
      if (this._nodeDestroyed || touch.revision !== this.tableData.revision)
        return false;
      Object.assign(this.runningState, {
        status: this.getRunningStatusKey(running, networkPaused),
        running: this.getRunningLabel(running, networkPaused),
        networkPaused,
        connectedServer: touch.connectedServer,
      });
      this.updateConnectView();
      return true;
    },
    async syncLatestNodeOverview(showError = false) {
      const request = ++this._overviewRequest;
      try {
        const res = await this.$axios({
          url: apiRoot + "/touch",
        });
        if (this._nodeDestroyed || request !== this._overviewRequest)
          return false;
        if (res.data.code === "SUCCESS") {
          this.refreshTableData(
            res.data.data.touch,
            res.data.data.running,
            res.data.data.networkPaused
          );
          return true;
        }
        if (showError) {
          this.$buefy.toast.open({
            message: res.data.message || this.$t("common.fail"),
            type: "is-warning",
            position: "is-top",
            duration: 5000,
            queue: false,
          });
        }
      } catch (err) {
        if (this._nodeDestroyed || request !== this._overviewRequest)
          return false;
        if (showError) {
          this.$buefy.toast.open({
            message:
              err?.response?.data?.message ||
              err?.message ||
              this.$t("common.fail"),
            type: "is-warning",
            position: "is-top",
            duration: 5000,
            queue: false,
          });
        }
      }
      return false;
    },
    handleClickConnectedServer(which) {
      const that = this;
      this.showSidebar = false;
      this.resetFilters();
      this.locateTabToConnected(which);
      let tabIndex = -1;
      let targetPageKey = null;
      let targetPageNum = 1;
      if (which._type === "server") {
        tabIndex = 1;
        const idx = this.tableData.servers.findIndex((s) => s.id === which.id);
        if (idx >= 0) {
          targetPageKey = "servers";
          targetPageNum = Math.floor(idx / 100) + 1;
        }
      } else {
        tabIndex = 2 + which.sub;
        const sub = this.tableData.subscriptions[which.sub];
        if (sub) {
          const idx = sub.servers.findIndex((s) => s.id === which.id);
          if (idx >= 0) {
            targetPageKey = sub.id;
            targetPageNum = Math.floor(idx / 100) + 1;
          }
        }
      }
      if (targetPageKey !== null) {
        this.$nextTick(() => {
          this.$set(this.currentPage, targetPageKey, targetPageNum);
        });
      }
      let tryCnt = 0;
      const maxTry = 5;
      const tryInterval = 500;

      function waitingAndLocate() {
        if (
          !document
            .querySelector(
              `.main-tabs > .tabs > ul > li:nth-child(${1 + tabIndex})`
            )
            .classList.contains("is-active")
        ) {
          tryCnt++;
          if (tryCnt > maxTry) {
            return;
          }
          setTimeout(waitingAndLocate, tryInterval);
          return;
        }
        console.log("ok");
        that.$nextTick(() => {
          let nodes = document.querySelectorAll(".main-tabs .b-table");
          if (which._type === "subscriptionServer") {
            // solid
            tabIndex = 2;
          }
          nodes = nodes[tabIndex].querySelectorAll("table > tbody > tr");
          const node = Array.from(nodes).find(
            (node) =>
              parseInt(
                node.querySelector('td[data-label="ID"]')?.textContent
              ) === which.id
          );
          if (!node) {
            console.warn("node not found");
            return;
          }
          node.scrollIntoView({ block: "center", inline: "center" });
          let highlightClass = "highlight-row-connected";
          if (that.runningState.running !== that.$t("common.isRunning")) {
            highlightClass = "highlight-row-disconnected";
          }
          node.classList.add(highlightClass);
          setTimeout(() => {
            node.classList.remove(highlightClass);
            setTimeout(() => {
              node.classList.add(highlightClass);
              setTimeout(() => {
                node.classList.remove(highlightClass);
              }, 200);
            }, 50);
          }, 200);
        });
      }

      waitingAndLocate();
    },
    sortNumberServers(a, b, isAsc) {
      if (!isAsc) {
        return a.servers.length < b.servers.length ? 1 : -1;
      }
      return a.servers.length > b.servers.length ? 1 : -1;
    },
    latencyDescription(row) {
      const value = row.pingLatency;
      if (!value || value === "testing...") return value;
      const meta = row.latencyMeta;
      if (!meta) return this.$t("latency.history") + " · " + value;
      const kind =
        meta.kind === "tcp"
          ? "TCP"
          : meta.customTarget
          ? this.$t("latency.custom")
          : "HTTP";
      return [
        kind,
        value,
        meta.measuredAt && new Date(meta.measuredAt * 1000).toLocaleString(),
      ]
        .filter(Boolean)
        .join(" · ");
    },
    sortping(a, b, isAsc) {
      if (isNaN(parseInt(a.pingLatency))) {
        return 1;
      }
      if (isNaN(parseInt(b.pingLatency))) {
        return -1;
      }
      if (!isAsc) {
        return parseInt(a.pingLatency) < parseInt(b.pingLatency) ? 1 : -1;
      } else {
        return parseInt(a.pingLatency) > parseInt(b.pingLatency) ? 1 : -1;
      }
    },
    sortConnections(a, b, isAsc) {
      // when sorted, only connected servers on top
      // desc: error > high ping > low ping > unconnected
      // asc: low ping > high ping > error > unconnected
      if (a.connected && !b.connected) {
        return -1;
      }
      if (!a.connected && b.connected) {
        return 1;
      }
      if (!isAsc) {
        if (isNaN(parseInt(a.pingLatency))) {
          return -1;
        }
        if (isNaN(parseInt(b.pingLatency))) {
          return 1;
        }
        return parseInt(a.pingLatency) < parseInt(b.pingLatency) ? 1 : -1;
      } else {
        if (isNaN(parseInt(a.pingLatency))) {
          return 1;
        }
        if (isNaN(parseInt(b.pingLatency))) {
          return -1;
        }
        return parseInt(a.pingLatency) > parseInt(b.pingLatency) ? 1 : -1;
      }
    },
    filterConnectedServer(servers, outbound = this.outbound) {
      const connectedServers = [];
      if (servers instanceof Array) {
        for (let s of servers) {
          if (s.outbound === outbound) {
            connectedServers.push(s);
          }
        }
        return connectedServers.length ? connectedServers : null;
      }
      return servers;
    },
    updateConnectView() {
      let connectedServer = this.runningState.connectedServer;
      // associate outbounds and servers
      const outboundMap = {};
      if (Array.isArray(this.runningState.connectedServer)) {
        this.runningState.connectedServer.forEach((cs) => {
          const server = locateServer(this.tableData, cs);
          if (!server) {
            return;
          }
          const outboundKey = cs.outbound || "proxy";
          if (
            Object.prototype.hasOwnProperty.call(outboundMap, outboundKey) &&
            typeof outboundMap[outboundKey] !== "number"
          ) {
            outboundMap[outboundKey] = 1;
          }
          if (typeof outboundMap[outboundKey] === "number") {
            outboundMap[outboundKey]++;
          } else {
            outboundMap[outboundKey] = server.name || server.address || "";
          }
        });
      }
      this.runningState.outboundToServerName = outboundMap;

      connectedServer = this.filterConnectedServer(connectedServer);
      // clear connected state
      this.tableData.servers.forEach((v) => {
        v.connected && (v.connected = false);
      });
      this.tableData.subscriptions.forEach((s) => {
        s.servers.forEach((v) => {
          v.connected && (v.connected = false);
        });
      });
      this.connectedServerInfo = [];
      if (connectedServer) {
        const connectedList = Array.isArray(connectedServer)
          ? connectedServer
          : [connectedServer];
        for (const which of connectedList) {
          const server = locateServer(this.tableData, which);
          if (!server) {
            continue;
          }
          server.connected = true;
          let subscription_name = null;
          if (which._type === "subscriptionServer") {
            const subObj = this.tableData.subscriptions?.[which.sub];
            subscription_name = subObj?.host ? subObj.host.toUpperCase() : null;
          }
          this.connectedServerInfo.push({
            info: {
              ...server,
              subscription_name,
              alive: null,
              delay: null,
              outbound_tag: null,
              last_seen_time: null,
              last_error_reason: null,
              last_try_time: null,
            },
            which,
            showContent: true,
            selected: false,
          });
        }
      }

      this.connectedServerInfo.sort((x, y) =>
        (x.info.name || "").localeCompare(y.info.name || "")
      );

      const nextSubFlags = new Array(this.tableData.subscriptions.length).fill(
        false
      );
      this.connectedServerInTab.server = false;
      if (connectedServer) {
        const connectedList = Array.isArray(connectedServer)
          ? connectedServer
          : [connectedServer];
        for (const s of connectedList) {
          if (s._type === "server") {
            this.connectedServerInTab.server = true;
          } else if (
            s._type === "subscriptionServer" &&
            typeof s.sub === "number" &&
            s.sub >= 0
          ) {
            nextSubFlags[s.sub] = true;
          }
        }
      }
      this.$set(this.connectedServerInTab, "subscriptionServer", nextSubFlags);
      this.$emit("input", this.runningState);
    },
    // notifyStopped is called by the parent (App.vue) when a WebSocket
    // running_state message with running=false is received (e.g. TinyTun
    // crashed or transparent proxy paused because the physical network is down).
    // It immediately updates the local running state so the UI reflects the
    // correct status without waiting for the next /touch poll.
    notifyStopped(networkPaused = false) {
      const next = this.getRunningLabel(false, networkPaused);
      const nextStatus = this.getRunningStatusKey(false, networkPaused);
      if (
        this.runningState.running !== next ||
        this.runningState.status !== nextStatus ||
        this.runningState.networkPaused !== networkPaused
      ) {
        Object.assign(this.runningState, {
          status: nextStatus,
          running: next,
          networkPaused,
        });
        this.$emit("input", this.runningState);
      }
    },
    notifyRunning(networkPaused = false) {
      const next = this.getRunningLabel(true, networkPaused);
      const nextStatus = this.getRunningStatusKey(true, networkPaused);
      if (
        this.runningState.running !== next ||
        this.runningState.status !== nextStatus ||
        this.runningState.networkPaused !== networkPaused
      ) {
        Object.assign(this.runningState, {
          status: nextStatus,
          running: next,
          networkPaused,
        });
        this.$emit("input", this.runningState);
      }
    },
    locateTabToConnected(which) {
      let whichServer = which;
      if (!whichServer) {
        whichServer = this.runningState.connectedServer;
      }
      if (!whichServer) {
        return;
      }
      whichServer = this.filterConnectedServer(whichServer);
      if (!whichServer) {
        return;
      }
      if (whichServer instanceof Array) {
        whichServer = whichServer[0];
      }
      let sub = whichServer.sub;
      let subscriptionServersOffset = 2;
      let serversOffset = 1;
      // if (this.tableData.subscriptions.length > 0) {
      //   subscriptionServersOffset++;
      //   serversOffset++;
      // }
      // if (this.tableData.servers.length > 0) {
      //   subscriptionServersOffset++;
      // }
      if (whichServer._type === CONST.SubscriptionServerType) {
        this.tab = sub + subscriptionServersOffset;
      } else if (whichServer._type === CONST.ServerType) {
        this.tab = serversOffset;
      }
    },
    handleClickImport() {
      this.showModalImport = true;
    },
    deleteSelectedServers() {
      if (this.deletingSelected || !this.checkedRows.length) {
        return;
      }
      this.deletingSelected = true;
      this.$axios({
        url: apiRoot + "/touch",
        method: "delete",
        data: {
          revision: this.tableData.revision,
          touches: this.checkedRows.map((x) => {
            return {
              id: x.id,
              _type: x._type,
            };
          }),
        },
      })
        .then((res) => {
          if (res.data.message === "preview_changed") return this.reviewStale();
          if (res.data.code === "SUCCESS") {
            this.checkedRows = [];
            this.syncLatestNodeOverview();
          } else {
            this.$buefy.toast.open({
              message: res.data.message,
              type: "is-warning",
              position: "is-top",
              duration: 5000,
              queue: false,
            });
          }
        })
        .catch(() => {})
        .finally(() => {
          this.deletingSelected = false;
        });
    },
    handleClickDelete() {
      this.$buefy.dialog.confirm({
        title: this.$t("delete.title"),
        message: this.$t("delete.message"),
        confirmText: this.$t("operations.delete"),
        cancelText: this.$t("operations.cancel"),
        type: "is-danger",
        hasIcon: true,
        icon: "alert-circle-outline",
        onConfirm: () => this.deleteSelectedServers(),
      });
    },
    isConnectedInCurrent(row, sub) {
      return (
        !!row.connected ||
        this.isNodeInOutbound(row, sub, this.outbound || "proxy")
      );
    },
    handleClickAboutConnection(row, sub) {
      if (locateServer(this.tableData, { ...row, sub }) !== row)
        return this.reviewStale();
      if (!this.isConnectedInCurrent(row, sub)) {
        this.connectToProxyGroup(row, sub, this.outbound);
        return;
      }
      if (this.disconnecting) {
        return;
      }
      this.disconnecting = true;
      this.$axios({
        url: apiRoot + "/connection",
        method: "delete",
        data: {
          revision: this.tableData.revision,
          id: row.id,
          _type: row._type,
          sub: sub,
          outbound: this.outbound,
        },
      })
        .then((res) => {
          if (res.data.message === "preview_changed") return this.reviewStale();
          if (res.data.code === "SUCCESS") {
            this.applyConnectionState(res.data.data);
            this.syncLatestNodeOverview();
          } else {
            this.$buefy.toast.open({
              message: res.data.message,
              type: "is-warning",
              position: "is-top",
              duration: 5000,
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
            position: "is-top",
            duration: 5000,
            queue: false,
          });
        })
        .finally(() => {
          this.disconnecting = false;
        });
    },
    normalizeProxyGroups(groups) {
      const seen = new Set();
      const normalized = [];
      if (groups instanceof Array) {
        for (const group of groups) {
          if (typeof group !== "string") {
            continue;
          }
          if (!group || seen.has(group)) {
            continue;
          }
          seen.add(group);
          normalized.push(group);
        }
      }
      if (!seen.has("proxy")) {
        normalized.unshift("proxy");
      }
      return normalized;
    },
    connectedTouches() {
      const connected = this.runningState.connectedServer;
      if (connected instanceof Array) {
        return connected;
      }
      return connected ? [connected] : [];
    },
    isSameNodeTouch(row, sub, which) {
      if (!which || which._type !== row._type || which.id !== row.id) {
        return false;
      }
      if (row._type === "subscriptionServer") {
        return which.sub === sub;
      }
      return true;
    },
    // 判断某节点是否已连接到指定分组，用于下拉菜单黄色高亮
    isNodeInOutbound(row, sub, outboundName) {
      return this.connectedTouches().some(
        (which) =>
          this.isSameNodeTouch(row, sub, which) &&
          (which.outbound || "proxy") === outboundName
      );
    },
    // 节点加入任意代理分组后，将“添加到”按钮显示为已添加状态。
    isNodeInAnyOutbound(row, sub) {
      return this.connectedTouches().some((which) =>
        this.isSameNodeTouch(row, sub, which)
      );
    },
    openPickProxyGroup(row, sub) {
      const groups = this.normalizeProxyGroups(this.outbounds);
      if (groups.length === 1) {
        this.connectToProxyGroup(row, sub, groups[0]);
        return;
      }
      this.$buefy.modal.open({
        parent: this,
        component: ModalPickProxyGroup,
        hasModalCard: true,
        canCancel: true,
        props: {
          groups,
          initialGroup: this.outbound || "proxy",
        },
        events: {
          select: (selectedGroup) => {
            this.connectToProxyGroup(row, sub, selectedGroup);
          },
        },
      });
    },
    connectToProxyGroup(row, sub, outbound) {
      if (locateServer(this.tableData, { ...row, sub }) !== row)
        return this.reviewStale();
      let cancel;
      let loading = this.$buefy.loading.open();
      waitingConnected(
        this.$axios({
          url: apiRoot + "/connection",
          method: "post",
          data: {
            revision: this.tableData.revision,
            id: row.id,
            _type: row._type,
            sub: sub,
            outbound,
          },
          cancelToken: new axios.CancelToken(function executor(c) {
            cancel = c;
          }),
        })
          .then((res) => {
            loading.close();
            if (res.data.message === "preview_changed")
              return this.reviewStale();
            if (res.data.code === "SUCCESS") {
              this.applyConnectionState(res.data.data);
              this.syncLatestNodeOverview();
            } else {
              this.$buefy.toast.open({
                message: res.data.message,
                type: "is-warning",
                position: "is-top",
                duration: 5000,
                queue: false,
              });
            }
          })
          .catch((err) => {
            loading.close();
            this.$buefy.toast.open({
              message:
                err?.response?.data?.message ||
                err?.message ||
                this.$t("common.fail"),
              type: "is-warning",
              position: "is-top",
              duration: 5000,
              queue: false,
            });
          }),
        3 * 1000,
        cancel
      );
    },
    toggleNodeInGroup(row, sub, group) {
      if (locateServer(this.tableData, { ...row, sub }) !== row)
        return this.reviewStale();
      const targetType = row._type;
      const targetSub = targetType === "subscriptionServer" ? sub : 0;
      const targetId = row.id;
      const currentMembers = this.connectedTouches()
        .filter((w) => (w.outbound || "proxy") === group)
        .map((w) => ({
          id: w.id,
          _type: w._type,
          sub: w._type === "subscriptionServer" ? w.sub : 0,
          outbound: group,
        }));

      const sameWhich = (w) => {
        if (w._type !== targetType || w.id !== targetId) {
          return false;
        }
        if (targetType === "subscriptionServer") {
          return w.sub === targetSub;
        }
        return true;
      };

      let nextMembers;
      if (this.isNodeInOutbound(row, sub, group)) {
        nextMembers = currentMembers.filter((w) => !sameWhich(w));
      } else {
        nextMembers = currentMembers.concat([
          {
            id: targetId,
            _type: targetType,
            sub: targetSub,
            outbound: group,
          },
        ]);
      }

      const loading = this.$buefy.loading.open();
      this.$axios({
        url: apiRoot + "/outboundConnections",
        method: "put",
        data: {
          outbound: group,
          revision: this.tableData.revision,
          touches: nextMembers,
        },
      })
        .then((res) => {
          loading.close();
          if (res.data.message === "preview_changed") return this.reviewStale();
          if (res.data.code === "SUCCESS") {
            this.applyConnectionState(res.data.data);
            this.syncLatestNodeOverview();
          } else {
            this.$buefy.toast.open({
              message: res.data.message || this.$t("common.fail"),
              type: "is-warning",
              position: "is-top",
              duration: 5000,
              queue: false,
            });
          }
        })
        .catch((err) => {
          loading.close();
          this.$buefy.toast.open({
            message:
              err?.response?.data?.message ||
              err?.message ||
              this.$t("common.fail"),
            type: "is-warning",
            position: "is-top",
            duration: 5000,
            queue: false,
          });
        });
    },
    handleClickLatency(ping) {
      if (this.latencyTesting) {
        return;
      }
      const table = this.tableData;
      const touches = this.connectableCheckedTouches;
      if (!touches.length) return;
      const targets = touches
        .map((which) => locateServer(table, which))
        .filter(Boolean);
      this.latencyTesting = true;
      this.latencyCancel = ping ? null : axios.CancelToken.source();
      const previous = new Map(targets.map((row) => [row, row.pingLatency]));
      targets.forEach((x) => this.$set(x, "pingLatency", "testing..."));
      let timerTip = setTimeout(() => {
        this.$buefy.toast.open({
          message: this.$t("latency.message"),
          type: "is-primary",
          position: "is-top",
          duration: 5000,
          queue: false,
        });
      }, 10 * 1200);
      const resetTargets = () => {
        targets.forEach((x) => {
          if (x.pingLatency === "testing...") {
            this.$set(x, "pingLatency", previous.get(x) || "");
          }
        });
      };
      this.$axios({
        url: apiRoot + (ping ? "/pingLatency" : "/httpLatency"),
        method: ping ? "get" : "post",
        params: ping
          ? { whiches: JSON.stringify(touches), revision: table.revision }
          : undefined,
        data: ping ? undefined : { whiches: touches, revision: table.revision },
        cancelToken: this.latencyCancel?.token,
        timeout: 0,
      })
        .then((res) => {
          if (res.data.message === "preview_changed") {
            resetTargets();
            return this.reviewStale();
          }
          handleResponse(
            res,
            this,
            () => {
              if (!ping) {
                resetTargets();
                if (res.data.data.skipped) {
                  this.$buefy.toast.open({
                    message: this.$t("latency.skipped", {
                      count: res.data.data.skipped,
                    }),
                    type: "is-warning",
                  });
                }
                this.syncLatestNodeOverview(true);
                return;
              }
              (res.data.data.whiches || []).forEach((x) => {
                const server = locateServer(table, x);
                if (server) {
                  this.$set(server, "pingLatency", x.pingLatency);
                  this.$set(server, "latencyMeta", {
                    kind: "tcp",
                    measuredAt: Math.floor(Date.now() / 1000),
                  });
                }
              });
              resetTargets();
              this.updateConnectView();
            },
            () => {
              this.$buefy.toast.open({
                message: res.data.message,
                type: "is-warning",
                position: "is-top",
                queue: false,
                duration: 5000,
              });
              resetTargets();
            }
          );
        })
        .catch(() => {
          resetTargets();
        })
        .finally(() => {
          clearTimeout(timerTip);
          this.latencyCancel = null;
          this.latencyTesting = false;
        });
    },
    // eslint-disable-next-line no-unused-vars
    handleTabsChange(index) {
      // store the index in local storage to remember the tab.
      localStorage.lastNodeTab = index;
      this.checkedRows = [];
      this.protocolFilter = "";
      this.hideDisabled = false;
      if (index < 2 && this.quickFilter === "fav") {
        this.quickFilter = "all";
      }
    },
    isCheckedRowsConnectable() {
      return this.connectableCheckedTouches.length > 0;
    },
    areAllCheckedInOutbound(group) {
      const touches = this.connectableCheckedTouches;
      if (!touches.length) return false;
      return touches.every((t) =>
        this.isNodeInOutbound({ id: t.id, _type: t._type }, t.sub, group)
      );
    },
    async handleBatchConnect(targetGroup) {
      const group = targetGroup || this.outbound || "proxy";
      const selected = this.connectableCheckedTouches;
      if (!selected.length) return;

      const touchKey = (w) =>
        `${w._type}/${w.id}/${
          w._type === CONST.SubscriptionServerType ? w.sub : 0
        }`;

      const currentMembers = this.connectedTouches()
        .filter((w) => (w.outbound || "proxy") === group)
        .map((w) => ({
          id: w.id,
          _type: w._type,
          sub: w._type === CONST.SubscriptionServerType ? w.sub : 0,
          outbound: group,
        }));

      const seen = new Set(currentMembers.map(touchKey));
      const nextMembers = currentMembers.slice();
      let addedCount = 0;
      for (const t of selected) {
        const item = {
          id: t.id,
          _type: t._type,
          sub: t._type === CONST.SubscriptionServerType ? t.sub ?? 0 : 0,
          outbound: group,
        };
        const key = touchKey(item);
        if (!seen.has(key)) {
          seen.add(key);
          nextMembers.push(item);
          addedCount++;
        }
      }

      if (addedCount === 0 && this.runningState.status === "running") {
        this.checkedRows = [];
        return;
      }

      const loading = this.$buefy.loading.open();
      try {
        let res = await this.$axios({
          url: apiRoot + "/outboundConnections",
          method: "put",
          data: {
            outbound: group,
            revision: this.tableData.revision,
            touches: nextMembers,
          },
        });
        if (res.data?.message === "preview_changed") return this.reviewStale();
        if (!res.data || res.data.code !== "SUCCESS") {
          this.$buefy.toast.open({
            message: res.data?.message || this.$t("common.fail"),
            type: "is-warning",
            position: "is-top",
            duration: 5000,
            queue: false,
          });
          return;
        }
        // Start v2ray-core if it is not yet running so batch connect takes effect immediately
        if (!res.data.data.running && nextMembers.length > 0) {
          const startRes = await this.$axios({
            url: apiRoot + "/v2ray",
            method: "post",
          });
          if (startRes.data?.code !== "SUCCESS") {
            throw new Error(startRes.data?.message || this.$t("common.fail"));
          }
          res = startRes;
        }
        this.applyConnectionState(res.data.data);
        this.checkedRows = [];
        this.$buefy.toast.open({
          message: this.$t("nodeFilter.batchConnectSuccess", {
            count: addedCount || selected.length,
            group: group.toUpperCase(),
          }),
          type: "is-success",
          position: "is-top",
          duration: 2500,
          queue: false,
        });
      } catch (err) {
        this.$buefy.toast.open({
          message:
            err?.response?.data?.message ||
            err?.message ||
            this.$t("common.fail"),
          type: "is-warning",
          position: "is-top",
          duration: 5000,
          queue: false,
        });
      } finally {
        this.syncLatestNodeOverview();
        loading.close();
      }
    },
    async handleBatchDisconnect(targetGroup) {
      const group = targetGroup || this.outbound || "proxy";
      const selected = this.connectableCheckedTouches;
      if (!selected.length) return;

      const touchKey = (w) =>
        `${w._type}/${w.id}/${
          w._type === CONST.SubscriptionServerType ? w.sub : 0
        }`;
      const removeKeys = new Set(
        selected.map((t) =>
          touchKey({
            id: t.id,
            _type: t._type,
            sub: t._type === CONST.SubscriptionServerType ? t.sub ?? 0 : 0,
          })
        )
      );

      const currentMembers = this.connectedTouches()
        .filter((w) => (w.outbound || "proxy") === group)
        .map((w) => ({
          id: w.id,
          _type: w._type,
          sub: w._type === CONST.SubscriptionServerType ? w.sub : 0,
          outbound: group,
        }));
      const nextMembers = currentMembers.filter(
        (w) => !removeKeys.has(touchKey(w))
      );
      const removedCount = currentMembers.length - nextMembers.length;
      if (removedCount <= 0) return;

      const loading = this.$buefy.loading.open();
      try {
        const res = await this.$axios({
          url: apiRoot + "/outboundConnections",
          method: "put",
          data: {
            outbound: group,
            revision: this.tableData.revision,
            touches: nextMembers,
          },
        });
        if (res.data?.message === "preview_changed") return this.reviewStale();
        if (!res.data || res.data.code !== "SUCCESS") {
          this.$buefy.toast.open({
            message: res.data?.message || this.$t("common.fail"),
            type: "is-warning",
            position: "is-top",
            duration: 5000,
            queue: false,
          });
          return;
        }
        this.applyConnectionState(res.data.data);
        this.checkedRows = [];
        this.syncLatestNodeOverview();
        this.$buefy.toast.open({
          message: this.$t("nodeFilter.batchDisconnectSuccess", {
            count: removedCount,
            group: group.toUpperCase(),
          }),
          type: "is-success",
          position: "is-top",
          duration: 2500,
          queue: false,
        });
      } catch (err) {
        this.$buefy.toast.open({
          message:
            err?.response?.data?.message ||
            err?.message ||
            this.$t("common.fail"),
          type: "is-warning",
          position: "is-top",
          duration: 5000,
          queue: false,
        });
      } finally {
        loading.close();
      }
    },
    isCheckedRowsDeletable() {
      // CONST.SubscriptionServerType is not deletable
      return (
        this.checkedRows.length > 0 &&
        this.checkedRows.every((x) => x._type !== CONST.SubscriptionServerType)
      );
    },
    isCheckedRowsPingable() {
      // CONST.SubscriptionServerType is not deletable
      return (
        this.checkedRows.length > 0 &&
        this.checkedRows.some(
          (x) =>
            x._type === CONST.ServerType ||
            x._type === CONST.SubscriptionServerType
        )
      );
    },
    isCheckedRowsExportable() {
      return this.checkedRows.length > 0;
    },
    getTouchFromCheckedRow(row) {
      const { id, _type } = row;
      if (_type === CONST.SubscriptionServerType) {
        const sub = this.tableData.subscriptions.findIndex(
          (subscription) => subscription.servers?.[id - 1] === row
        );
        return sub < 0 ? null : { id, _type, sub };
      }
      const list =
        _type === CONST.SubscriptionType
          ? this.tableData.subscriptions
          : this.tableData.servers;
      return list[id - 1] === row ? { id, _type, sub: null } : null;
    },
    async collectSelectedSharingAddresses() {
      const touches = this.checkedRows
        .map((row) => this.getTouchFromCheckedRow(row))
        .filter(Boolean);
      const requests = touches.map((touch) =>
        this.$axios({
          url: apiRoot + "/sharingAddress",
          method: "get",
          params: { touch, revision: this.tableData.revision },
        })
      );
      const responses = await Promise.all(requests);
      return responses
        .map((res) => {
          if (!res?.data || res.data.code !== "SUCCESS") {
            throw new Error(res?.data?.message || this.$t("common.fail"));
          }
          return res.data.data.sharingAddress || "";
        })
        .filter((address) => !!address);
    },
    async buildSelectedNodesExportText() {
      const addresses = await this.collectSelectedSharingAddresses();
      if (!addresses.length) {
        throw new Error(this.$t("common.fail"));
      }
      return addresses.join("\n");
    },
    async copyTextToClipboard(text) {
      if (navigator?.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
        return;
      }
      const textarea = document.createElement("textarea");
      textarea.value = text;
      textarea.style.position = "fixed";
      textarea.style.left = "-9999px";
      document.body.appendChild(textarea);
      textarea.select();
      document.execCommand("copy");
      document.body.removeChild(textarea);
    },
    downloadTextFile(text) {
      const timestamp = dayjs().format("YYYYMMDD-HHmmss-SSS");
      const blob = new Blob([text], { type: "text/plain;charset=utf-8" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `${timestamp}.txt`;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
    },
    async handleClickExportSelected(mode) {
      if (!this.isCheckedRowsExportable()) {
        return;
      }
      try {
        const exportText = await this.buildSelectedNodesExportText();
        if (mode === "copy") {
          await this.copyTextToClipboard(exportText);
        } else if (mode === "download") {
          this.downloadTextFile(exportText);
        }
        this.$buefy.toast.open({
          message: this.$t("common.success"),
          type: "is-success",
          position: "is-top",
          duration: 2500,
          queue: false,
        });
      } catch (err) {
        if (err?.message === "preview_changed") return this.reviewStale();
        this.$buefy.toast.open({
          message: err?.message || this.$t("common.fail"),
          type: "is-warning",
          position: "is-top",
          duration: 5000,
          queue: false,
        });
      }
    },
    handleClickShare(row, sub) {
      const TYPE_MAP = {
        [CONST.SubscriptionServerType]: "SERVER",
        [CONST.ServerType]: "SERVER",
        [CONST.SubscriptionType]: "SUBSCRIPTION",
      };
      this.$axios({
        url: apiRoot + "/sharingAddress",
        method: "get",
        params: {
          revision: this.tableData.revision,
          touch: {
            id: row.id,
            _type: row._type,
            sub,
          },
        },
      }).then((res) => {
        if (res.data.message === "preview_changed") return this.reviewStale();
        handleResponse(res, this, () => {
          this.$buefy.modal.open({
            width: 500,
            component: ModalSharing,
            props: {
              title: TYPE_MAP[row._type],
              sharingAddress: res.data.data.sharingAddress,
              shortDesc: row.name || row.host || row.address,
              type: row._type,
            },
          });
        });
      });
    },
    handleClickUpdateSubscription(row) {
      if (this.updatingSubscriptions[row.id]) {
        return;
      }
      this.$set(this.updatingSubscriptions, row.id, true);
      this.$axios({
        url: apiRoot + "/subscription",
        method: "put",
        data: {
          id: row.id,
          sourceID: row.sourceID,
          _type: row._type,
        },
      })
        .then((res) => {
          handleResponse(res, this, () => {
            this.syncLatestNodeOverview();
            this.$buefy.toast.open({
              message: this.$t("common.success"),
              type: "is-success",
              position: "is-top",
              duration: 5000,
              queue: false,
            });
          });
        })
        .catch(() => {})
        .finally(() => {
          this.$delete(this.updatingSubscriptions, row.id);
        });
    },
    handleClickCreate() {
      this.modalServerReadOnly = false;
      this.which = null;
      this.showModalServer = true;
    },
    handleClickModifyServer(row) {
      this.modalServerReadOnly = false;
      this.which = { checkRevision: this.tableData.revision, ...row };
      this.which.servers = [];
      this.showModalServer = true;
    },
    handleClickViewServer(row, sub) {
      this.modalServerReadOnly = true;
      this.which = { ...row, sub, checkRevision: this.tableData.revision };
      this.showModalServer = true;
    },
    handleModalServerSubmit(url, done) {
      this.$axios({
        url: apiRoot + "/import",
        method: "post",
        data: {
          url: url,
          checkRevision: this.which?.checkRevision,
          which: this.which,
        },
        timeout: 0,
      })
        .then((res) => {
          if (res.data.message === "preview_changed") {
            this.showModalServer = false;
            return this.reviewStale();
          }
          handleResponse(res, this, () => {
            this.$buefy.toast.open({
              message: this.$t("common.success"),
              type: "is-success",
              position: "is-top",
              duration: 3000,
              queue: false,
            });
            this.showModalServer = false;
            this.syncLatestNodeOverview();
          });
        })
        .catch(() => {})
        .finally(() => {
          if (typeof done === "function") {
            done();
          }
        });
    },
    handleClickModifySubscription(row) {
      this.which = { checkRevision: this.tableData.revision, ...row };
      this.which.servers = [];
      this.which.extra = Object.assign({}, row.extra || {});
      this.showModalSubscription = true;
    },
    handleModalSubscriptionSubmit(subscription, done) {
      this.$axios({
        url: apiRoot + "/subscription",
        method: "patch",
        data: {
          subscription: {
            ...subscription,
            checkRevision: this.which?.checkRevision,
          },
        },
      })
        .then((res) => {
          if (res.data.message === "preview_changed") {
            this.showModalSubscription = false;
            return this.reviewStale();
          }
          handleResponse(res, this, () => {
            this.$buefy.toast.open({
              message: this.$t("common.success"),
              type: "is-success",
              position: "is-top",
              duration: 3000,
              queue: false,
            });
            this.showModalSubscription = false;
            this.syncLatestNodeOverview();
          });
        })
        .catch(() => {})
        .finally(() => {
          if (typeof done === "function") {
            done();
          }
        });
    },
    formatBytes(bytes) {
      if (!bytes || bytes <= 0) return "0B";
      const units = ["B", "KB", "MB", "GB", "TB"];
      let i = 0;
      let v = bytes;
      while (v >= 1024 && i < units.length - 1) {
        v /= 1024;
        i++;
      }
      return v.toFixed(v >= 100 || i === 0 ? 0 : 1) + units[i];
    },
    formatDate(unixSec) {
      const d = new Date(unixSec * 1000);
      const pad = (n) => String(n).padStart(2, "0");
      return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
    },
    expireClass(unixSec) {
      const days = (unixSec * 1000 - Date.now()) / 86400000;
      if (days < 7) return "expire-warning expire-critical";
      if (days < 14) return "expire-warning";
      return "";
    },
    updateSubscriptionExtra(
      subi,
      mutator,
      checkRevision = this.tableData.revision
    ) {
      const sub = this.tableData.subscriptions[subi];
      if (!sub) return;
      const clonedExtra = JSON.parse(JSON.stringify(sub.extra || {}));
      mutator(clonedExtra);
      this.$axios({
        url: apiRoot + "/subscription",
        method: "patch",
        data: {
          subscription: {
            id: sub.id,
            sourceID: sub.sourceID,
            checkRevision,
            _type: sub._type,
            address: sub.address,
            remarks: sub.remarks,
            autoSelect: sub.autoSelect,
            decryptPassword: sub.decryptPassword,
            extra: clonedExtra,
          },
        },
      })
        .then((res) => {
          if (res.data.message === "preview_changed") {
            return this.reviewStale();
          }
          handleResponse(res, this, () => {
            this.$set(sub, "extra", clonedExtra);
            this.syncLatestNodeOverview();
          });
        })
        .catch(() => {});
    },
    toggleNodeFav(row, subi) {
      this.updateSubscriptionExtra(subi, (extra) => {
        extra.favTags = extra.favTags || [];
        const idx = extra.favTags.indexOf(row.name);
        if (idx >= 0) extra.favTags.splice(idx, 1);
        else extra.favTags.push(row.name);
      });
    },
    toggleNodeDisabled(row, subi, revision = this.tableData.revision) {
      this.updateSubscriptionExtra(
        subi,
        (extra) => {
          extra.disabledTags = extra.disabledTags || [];
          const idx = extra.disabledTags.indexOf(row.name);
          if (idx >= 0) extra.disabledTags.splice(idx, 1);
          else extra.disabledTags.push(row.name);
        },
        revision
      );
    },
    loadNoviceMode() {
      if (!localStorage["token"]) return;
      this.$axios({ url: apiRoot + "/setting", method: "get" }).then((res) => {
        if (res.data && res.data.code === "SUCCESS" && res.data.data) {
          this.novice = !!res.data.data.setting.novice;
          this.$emit("novice-mode-change", this.novice);
        }
      });
    },
    openDetectRule() {
      this.$buefy.modal.open({
        parent: this,
        component: modalDetectRule,
        hasModalCard: true,
      });
    },
    handleClickConnections() {
      this.$buefy.modal.open({
        parent: this,
        component: modalConnections,
        hasModalCard: true,
        canCancel: true,
      });
    },
    removeNodeWithMemory(row, subi) {
      this.$buefy.dialog.confirm({
        message: this.$t("operations.removeNodeConfirm"),
        type: "is-danger",
        confirmText: this.$t("operations.delete"),
        cancelText: this.$t("operations.cancel"),
        onConfirm: () => {
          this.updateSubscriptionExtra(subi, (extra) => {
            extra.removedTags = extra.removedTags || [];
            if (extra.removedTags.indexOf(row.name) < 0) {
              extra.removedTags.push(row.name);
            }
          });
        },
      });
    },
  },
};
</script>

<style lang="scss" scoped>
td {
  font-size: 0.9em;
}

.node-section {
  width: 100%;
  max-width: var(--va-content-max-width, 1680px) !important;
  margin: 0.5rem auto 0;

  .hero-body {
    padding: 1rem 1.25rem 2.5rem;
  }

  .core-version-error {
    margin: 0.75rem 1.25rem 0;
  }

  .mdi {
    margin-right: 0.1em;
  }

  .operate-box {
    display: flex;
    flex-wrap: nowrap;
    align-items: center;
    gap: 0.35rem;

    > * {
      flex: 0 0 auto;
      margin-right: 0 !important;
    }
  }

  .node-action-icon {
    margin-right: 0.4rem;
    font-size: 1rem;
    line-height: 1;
    vertical-align: middle;
  }

  .node-connect-split {
    display: inline-flex;
    align-items: center;

    &.is-split {
      .node-connect-split__main,
      .node-connect-split__caret {
        &:hover:not(:disabled) {
          transform: none;
        }
      }

      .node-connect-split__main {
        border-top-right-radius: 0;
        border-bottom-right-radius: 0;

        &:hover,
        &:focus {
          position: relative;
          z-index: 2;
        }
      }

      .node-connect-split__caret {
        border-top-left-radius: 0;
        border-bottom-left-radius: 0;
        margin-left: -1px;
        padding-left: 0.3rem;
        padding-right: 0.3rem;

        &:hover,
        &:focus {
          position: relative;
          z-index: 2;
        }
      }
    }
  }
}

.node-surface {
  background: var(--va-surface);
  border: 1px solid var(--va-border);
  border-radius: var(--va-radius-md);
  box-shadow: var(--va-shadow-sm);
  padding: 1.05rem 1.25rem 1.2rem;
}

.node-action-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 1.05rem;
  padding-bottom: 0.9rem;
  border-bottom: 1px solid var(--va-border);
}

.node-action-bar__left,
.node-action-bar__right {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}

.node-action-bar__right {
  flex: 1 1 20rem;
  justify-content: flex-end;
}

.node-search-input {
  width: 240px;
  max-width: 100%;
}

.node-quick-filters {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.35rem;
}

.hide-disabled-toggle {
  margin-left: 0.25rem;
  font-size: 0.82rem;
}

.tab-connected-dot {
  display: inline-block;
  width: 0.48rem;
  height: 0.48rem;
  border-radius: 50%;
  background: var(--va-success);
  margin-right: 0.42rem;
  box-shadow: 0 0 0 2px var(--va-success-soft);
}

.tab-count {
  margin-left: 0.42rem;
  padding: 0.04rem 0.4rem;
  border-radius: 999px;
  background: var(--va-border);
  color: var(--va-text-muted);
  font-size: 0.68rem;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  line-height: 1.35;
}

.node-name-cell {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.38rem;
}

.node-name-text {
  font-weight: 600;
  color: var(--va-text);
  word-break: break-word;
}

.node-group-badge {
  display: inline-flex;
  align-items: center;
  padding: 0.08rem 0.46rem;
  border-radius: 999px;
  font-size: 0.67rem;
  font-weight: 700;
  letter-spacing: 0.03em;
  background: var(--va-primary-soft);
  color: var(--va-primary);
  border: 1px solid rgba(59, 108, 245, 0.2);
}

.node-disabled-badge,
.node-retained-badge {
  display: inline-flex;
  align-items: center;
  padding: 0.08rem 0.42rem;
  border-radius: 999px;
  font-size: 0.68rem;
  font-weight: 600;
  background: var(--va-danger-soft);
  color: var(--va-danger);
}

.node-retained-badge {
  background: var(--va-proto-other-bg);
  color: var(--va-proto-other-fg);
}

.protocol-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.16rem 0.54rem;
  border-radius: 6px;
  font-size: 0.72rem;
  font-weight: 600;
  letter-spacing: 0.02em;
  line-height: 1.3;
  background: var(--va-proto-other-bg);
  color: var(--va-proto-other-fg);
  border: 1px solid transparent;
  white-space: nowrap;

  &.proto-v2 {
    background: var(--va-proto-v2-bg);
    color: var(--va-proto-v2-fg);
  }

  &.proto-trojan {
    background: var(--va-proto-trojan-bg);
    color: var(--va-proto-trojan-fg);
  }

  &.proto-quic {
    background: var(--va-proto-quic-bg);
    color: var(--va-proto-quic-fg);
  }

  &.proto-ss {
    background: var(--va-proto-ss-bg);
    color: var(--va-proto-ss-fg);
  }

  &.proto-wg {
    background: var(--va-proto-wg-bg);
    color: var(--va-proto-wg-fg);
  }
}

.onboarding-card {
  max-width: 760px;
  margin: 1rem auto 0;
  padding: 1.75rem;
  border-radius: var(--va-radius-lg);
  background: var(--va-surface);
  border: 1px solid var(--va-border);
  box-shadow: var(--va-shadow-sm);
}

.onboarding-card__header {
  display: flex;
  align-items: center;
  gap: 1rem;
  margin-bottom: 1.25rem;
}

.onboarding-card__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 3rem;
  height: 3rem;
  border-radius: 12px;
  background: var(--va-primary-soft);
  color: var(--va-primary);
  font-size: 1.65rem;
  flex-shrink: 0;
}

.onboarding-card__title {
  font-size: 1.25rem;
  font-weight: 700;
  color: var(--va-text);
  margin: 0;
}

.onboarding-card__subtitle {
  margin: 0.25rem 0 0;
  color: var(--va-text-muted);
  font-size: 0.92rem;
}

.onboarding-steps {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 0.85rem;
  margin-bottom: 1.4rem;
}

.onboarding-step {
  padding: 0.95rem 1rem;
  border-radius: var(--va-radius-md);
  background: var(--va-surface-subtle);
  border: 1px solid var(--va-border);

  strong {
    display: block;
    margin-bottom: 0.35rem;
    font-size: 0.88rem;
    color: var(--va-text);
  }

  p {
    margin: 0;
    font-size: 0.82rem;
    line-height: 1.45;
    color: var(--va-text-muted);
  }
}

.onboarding-card__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.65rem;
}

.sidebar-drawer-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 1rem 1.1rem;
  border-bottom: 1px solid var(--va-border);
}

.sidebar-drawer-title {
  font-weight: 700;
  font-size: 0.98rem;
  color: var(--va-text);
}

.sidebar-drawer-hint {
  font-size: 0.78rem;
  color: var(--va-text-muted);
  margin-top: 0.15rem;
}

.sidebar-drawer-body {
  padding: 0.75rem;
  overflow-y: auto;
  flex: 1;
}

.ping-latency {
  font-size: 0.85em;
}

.subscription-announcement {
  max-width: 36ch;
  font-size: 0.875rem;
  summary {
    color: var(--va-primary);
    cursor: pointer;
  }
  p {
    margin-top: 0.35rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
}

.traffic-column {
  font-size: 0.8rem;

  .traffic-meter {
    margin-bottom: 0.25rem;
  }

  .traffic-line {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
    margin: 0 0 0.22rem;
    font-variant-numeric: tabular-nums;
    font-weight: 500;
    color: var(--va-text);
  }

  .traffic-pct {
    font-size: 0.72rem;
    font-weight: 700;
    color: var(--va-text-subtle);
  }

  .traffic-bar {
    height: 5px;
    border-radius: 999px;
    background: var(--va-surface-subtle);
    border: 1px solid var(--va-border);
    overflow: hidden;
  }

  .traffic-bar__fill {
    height: 100%;
    border-radius: 999px;
    transition: width 0.25s ease;

    &.is-good {
      background: linear-gradient(90deg, #10b981 0%, #34d399 100%);
    }

    &.is-warning {
      background: linear-gradient(90deg, #f59e0b 0%, #fbbf24 100%);
    }

    &.is-danger {
      background: linear-gradient(90deg, #ef4444 0%, #f87171 100%);
    }
  }

  .expire-warning {
    margin: 0;
    color: var(--va-warning);
    &.expire-critical {
      color: var(--va-danger);
      font-weight: 700;
    }
  }
}

@media screen and (max-width: 720px) {
  .node-section .hero-body {
    padding: 0.75rem 0.65rem 2rem;
  }

  .node-surface {
    padding: 0.75rem;
  }

  .node-action-bar__right {
    justify-content: flex-start;
  }

  .node-search-input {
    width: 100%;
  }

  .onboarding-steps {
    grid-template-columns: 1fr;
  }
}
</style>

<style lang="scss">
@import "bulma/sass/utilities/all.sass";

#toolbar.batch-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.65rem 1rem;
  margin-bottom: 0.85rem;
  position: sticky;
  top: 4rem;
  z-index: 10;
  background: var(--va-surface-elevated);
  border: 1px solid var(--va-primary);
  border-radius: var(--va-radius-md);
  box-shadow: var(--va-shadow-md);
  width: 100%;
  transition: box-shadow 0.16s ease;
}

.batch-toolbar__count {
  font-size: 0.86rem;
  font-weight: 700;
  color: var(--va-primary);
}

.batch-toolbar__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.45rem;
}

.is-disabled-node-row {
  opacity: 0.55;
}

.is-danger-menu-item {
  color: var(--va-danger) !important;
}

.node-group-option {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  width: 100%;
  padding: 0.25rem 0.5rem;
  border-radius: 4px;
}

.node-group-option--active {
  background-color: var(--va-primary-soft);
  color: var(--va-primary);
  font-weight: 600;
}

@keyframes loading-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.not-display {
  display: none;
}

table td,
table th {
  vertical-align: middle !important;
}

.dialog .mdi-alert-circle-outline {
  font-size: 40px;
}

.b-sidebar.node-status-sidebar > .sidebar-content.is-fixed {
  display: flex;
  flex-direction: column;
  top: 3.5rem;
  height: calc(100vh - 3.5rem);
  width: min(360px, 90vw);
  background-color: var(--va-surface);
  box-shadow: var(--va-shadow-md);

  .message {
    cursor: pointer;
    margin-bottom: 0.6rem;
  }
}

.node-status-card__header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-weight: 600;
  gap: 0.5rem;
}

.node-status-card__title {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.35rem;
  font-size: 0.92rem;
}

.node-status-card__subscription {
  font-size: 0.75rem;
  opacity: 0.85;
}

.node-status-card__group {
  font-size: 0.7rem;
  letter-spacing: 0.05em;
  text-transform: uppercase;
  border-radius: 999px;
  padding: 0.1rem 0.6rem;
  border: 1px solid var(--node-status-group-border, rgba(255, 255, 255, 0.6));
  background-color: var(--node-status-group-bg, rgba(255, 255, 255, 0.15));
  color: var(--node-status-group-color, inherit);
  white-space: nowrap;
}

.message.is-light .node-status-card__group {
  border-color: var(--node-status-group-light-border, rgba(0, 0, 0, 0.25));
  background-color: var(--node-status-group-light-bg, rgba(0, 0, 0, 0.05));
}

.node-status-card__body {
  font-size: 0.84rem;
}

.node-status-card__body p {
  margin-bottom: 0.2rem;
}

.node-status-card__body p:last-child {
  margin-bottom: 0;
}

/* Segmented Control Tabs & Table Polish — Style A */
.main-tabs {
  > .tabs {
    margin-bottom: 1.1rem;

    > ul {
      flex-grow: 0;
      flex-shrink: 1;
      display: inline-flex;
      flex-wrap: wrap;
      justify-content: center;
      gap: 4px;
      padding: 4px;
      border-radius: 12px;
      background: var(--va-surface-subtle);
      border: 1px solid var(--va-border);
      box-shadow: inset 0 1px 2px rgba(15, 23, 42, 0.04);

      > li {
        > a {
          border: 1px solid transparent !important;
          border-radius: 8px !important;
          padding: 0.36rem 0.85rem;
          font-size: 0.81rem;
          font-weight: 600;
          letter-spacing: 0.015em;
          color: var(--va-text-muted);
          background: transparent;
          transition: background-color 0.16s ease, color 0.16s ease,
            box-shadow 0.16s ease, border-color 0.16s ease;

          &:hover {
            color: var(--va-text);
            background: var(--va-surface-hover);
          }
        }

        &.is-active > a {
          background: var(--va-surface-elevated) !important;
          color: var(--va-primary) !important;
          border-color: var(--va-border) !important;
          box-shadow: 0 1px 3px rgba(15, 23, 42, 0.08),
            0 2px 6px rgba(59, 108, 245, 0.08);

          .tab-count {
            background: var(--va-primary-soft);
            color: var(--va-primary);
          }
        }
      }
    }
  }

  .tab-content {
    padding: 0;
  }

  .field > .label {
    font-size: 0.73rem;
    font-weight: 700;
    letter-spacing: 0.05em;
    text-transform: uppercase;
    color: var(--va-text-subtle);
    margin-bottom: 0.55rem;
  }

  .b-table {
    .table-wrapper {
      border: 1px solid var(--va-border);
      border-radius: var(--va-radius-sm);
      overflow-x: auto;
    }

    .table {
      margin-bottom: 0;

      thead th {
        font-size: 0.73rem;
        font-weight: 700;
        text-transform: uppercase;
        letter-spacing: 0.04em;
        color: var(--va-text-subtle);
        background: var(--va-surface-subtle);
        border-bottom: 1px solid var(--va-border);
        padding: 0.62rem 0.75rem;
        white-space: nowrap;
      }

      tbody td {
        padding: 0.58rem 0.75rem;
        border-color: var(--va-border);
        transition: background-color 0.12s ease;
      }

      tbody tr.is-connected-node-row td {
        background-color: var(--va-row-active-bg) !important;
      }

      tbody tr.is-connected-node-row td:first-child {
        box-shadow: inset 3px 0 0 var(--va-primary);
      }

      &.is-hoverable tbody tr.is-connected-node-row:hover td {
        background-color: var(--va-row-active-hover) !important;
      }
    }
  }
}

tr.highlight-row-connected {
  transition: background-color 0.05s linear;
  background-color: var(--node-highlight-connected);
}

tr.highlight-row-connected > td {
  transition: background-color 0.05s linear;
  background-color: var(--node-highlight-connected) !important;
}

tr.highlight-row-disconnected {
  transition: background-color 0.05s linear;
  background-color: var(--node-highlight-disconnected);
}

tr.highlight-row-disconnected > td {
  transition: background-color 0.05s linear;
  background-color: var(--node-highlight-disconnected) !important;
}

.click-through {
  pointer-events: none;
}

.address-column {
  max-width: 360px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--va-text-muted);
  font-size: 0.85em;
}

.latency-column {
  max-width: 120px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.latency-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.34rem;
  padding: 0.14rem 0.52rem;
  border-radius: 999px;
  font-size: 0.77rem;
  line-height: 1.25;
}

.latency-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex-shrink: 0;
  background: currentColor;
}

.latency-good {
  color: var(--va-latency-good);
  background: var(--va-latency-good-bg);
}

.latency-warn {
  color: var(--va-latency-warn);
  background: var(--va-latency-warn-bg);
}

.latency-bad {
  color: var(--va-latency-bad);
  background: var(--va-latency-bad-bg);
}

.latency-testing {
  color: var(--va-text-muted);
  background: var(--va-surface-subtle);
  font-style: italic;
  font-weight: 500;
}

.latency-empty {
  color: var(--va-text-subtle);
  background: transparent;
  padding-left: 0.2rem;
  font-weight: 400;
}

@media screen and (max-width: 1200px) {
  .address-column {
    max-width: 190px;
  }
}
</style>
