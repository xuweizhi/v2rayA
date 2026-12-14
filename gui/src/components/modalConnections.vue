<template>
  <div
    class="modal-card"
    style="max-width: 860px; width: calc(100vw - 2rem); margin: auto"
  >
    <header class="modal-card-head">
      <p class="modal-card-title">
        {{ $t("connections.title") }}
        <span style="font-size: 0.78em; color: var(--va-text-muted)">
          ({{ filteredConnections.length }})
        </span>
      </p>
      <button
        type="button"
        class="delete"
        :aria-label="$t('operations.close')"
        @click="$parent.close()"
      ></button>
    </header>
    <section class="modal-card-body">
      <div class="conn-toolbar">
        <b-button size="is-small" @click="paused = !paused">
          {{ paused ? $t("connections.resume") : $t("connections.pause") }}
        </b-button>
        <b-button size="is-small" @click="clearConnections">
          {{ $t("connections.clear") }}
        </b-button>
        <b-input
          v-model="search"
          size="is-small"
          :placeholder="$t('connections.searchPlaceholder')"
          style="max-width: 260px"
        />
        <span class="conn-note">{{ $t("connections.note") }}</span>
      </div>
      <b-table
        :data="filteredConnections"
        :per-page="200"
        :current-page.sync="page"
        hoverable
        style="max-height: 380px"
      >
        <b-table-column
          v-slot="p"
          field="time"
          :label="$t('connections.time')"
          width="90"
        >
          {{ formatTime(p.row.time) }}
        </b-table-column>
        <b-table-column
          v-slot="p"
          field="source"
          :label="$t('connections.source')"
          width="190"
        >
          <span class="code-font">{{ p.row.source }}</span>
        </b-table-column>
        <b-table-column v-slot="p" field="dest" :label="$t('connections.dest')">
          <span
            class="code-font dest-cell"
            :title="$t('connections.copyDest')"
            role="button"
            tabindex="0"
            @click="copyText(p.row.dest)"
            @keydown.enter.prevent="copyText(p.row.dest)"
            @keydown.space.prevent="copyText(p.row.dest)"
          >
            {{ p.row.dest }}
          </span>
        </b-table-column>
        <b-table-column
          v-slot="p"
          field="outbound"
          :label="$t('connections.outbound')"
          width="150"
        >
          {{ p.row.outbound }}
        </b-table-column>
        <b-table-column v-slot="p" :label="$t('operations.name')">
          <div class="conn-actions">
            <b-button
              size="is-small"
              type="is-primary"
              outlined
              @click="openRouting(p.row)"
            >
              {{ $t("connections.route") }}
            </b-button>
            <b-button size="is-small" @click="openDetector(p.row)">
              {{ $t("operations.detectRule") }}
            </b-button>
            <b-button
              size="is-small"
              type="is-info"
              outlined
              :disabled="!destHost(p.row)"
              @click="openCreateRule(p.row)"
            >
              {{ $t("connections.createRule") }}
            </b-button>
          </div>
        </b-table-column>
      </b-table>
    </section>
    <footer class="modal-card-foot flex-end">
      <b-button @click="$parent.close()">{{ $t("operations.close") }}</b-button>
    </footer>
    <b-modal
      v-model="showRuleDialog"
      has-modal-card
      trap-focus
      aria-role="dialog"
      aria-modal
    >
      <div
        class="modal-card"
        style="max-width: 460px; width: calc(100vw - 2rem); margin: auto"
      >
        <header class="modal-card-head">
          <p class="modal-card-title">{{ $t("connections.createRule") }}</p>
          <button
            type="button"
            class="delete"
            :aria-label="$t('operations.close')"
            @click="showRuleDialog = false"
          ></button>
        </header>
        <section class="modal-card-body">
          <b-field :label="$t('connections.domainPattern')">
            <b-input v-model="newRule.domains" class="code-font" />
          </b-field>
          <b-field :label="$t('dns.colServer')">
            <b-select v-model="newRule.server" expanded>
              <option value="localhost">localhost</option>
              <option value="223.5.5.5">223.5.5.5</option>
              <option value="119.29.29.29">119.29.29.29</option>
              <option value="1.0.0.1">1.0.0.1</option>
              <option value="https://dns.google/dns-query">
                https://dns.google/dns-query
              </option>
              <option value="https://1.1.1.1/dns-query">
                https://1.1.1.1/dns-query
              </option>
            </b-select>
          </b-field>
          <b-field :label="$t('dns.colOutbound')">
            <b-select v-model="newRule.outbound" expanded>
              <option value="direct">direct</option>
              <option v-for="out in outboundOptions" :key="out" :value="out">
                {{ out }}
              </option>
            </b-select>
          </b-field>
        </section>
        <footer class="modal-card-foot flex-end">
          <button class="button" type="button" @click="showRuleDialog = false">
            {{ $t("operations.cancel") }}
          </button>
          <button
            class="button is-primary"
            :class="{ 'is-loading': creatingRule }"
            :disabled="creatingRule"
            @click="createRule"
          >
            {{ $t("operations.saveApply") }}
          </button>
        </footer>
      </div>
    </b-modal>
  </div>
</template>

<script>
import ModalRoutingRules from "./modalRoutingRules";
import ModalDetectRule from "./modalDetectRule";
import { connectionQuery } from "@/assets/js/connectionEndpoint";
import { handleResponse } from "@/assets/js/utils";
export default {
  name: "ModalConnections",
  data: () => ({
    connections: [],
    clearedAfterTime: 0,
    paused: false,
    page: 1,
    search: "",
    timer: null,
    outbounds: ["proxy"],
    showRuleDialog: false,
    creatingRule: false,
    newRule: { domains: "", server: "223.5.5.5", outbound: "direct" },
  }),
  computed: {
    outboundOptions() {
      const list = ["proxy"];
      for (const out of this.outbounds || []) {
        if (out && out !== "direct" && !list.includes(out)) {
          list.push(out);
        }
      }
      return list;
    },
    filteredConnections() {
      let list = this.connections;
      if (this.clearedAfterTime > 0) {
        list = list.filter((c) => {
          const ts = new Date(c.time).getTime();
          return Number.isFinite(ts) && ts > this.clearedAfterTime;
        });
      }
      const q = (this.search || "").trim().toLowerCase();
      if (!q) return list;
      return list.filter(
        (c) =>
          (c.dest || "").toLowerCase().includes(q) ||
          (c.source || "").toLowerCase().includes(q) ||
          (c.outbound || "").toLowerCase().includes(q)
      );
    },
  },
  created() {
    this.$axios({ url: apiRoot + "/outbounds", method: "get" })
      .then((res) => {
        if (res.data && res.data.data && res.data.data.outbounds) {
          this.outbounds = res.data.data.outbounds;
        }
      })
      .catch(() => {});
    this.refresh();
    this.timer = setInterval(() => {
      if (!this.paused) this.refresh();
    }, 3000);
  },
  beforeDestroy() {
    if (this.timer) clearInterval(this.timer);
  },
  methods: {
    clearConnections() {
      let maxTime = Date.now();
      for (const c of this.connections) {
        const ts = new Date(c.time).getTime();
        if (Number.isFinite(ts) && ts > maxTime) {
          maxTime = ts;
        }
      }
      this.clearedAfterTime = maxTime;
      this.connections = [];
    },
    refresh() {
      this.$axios({
        url: apiRoot + "/connections?limit=500",
        method: "get",
      })
        .then((res) => {
          if (res.data && res.data.code === "SUCCESS" && res.data.data) {
            this.connections = res.data.data.connections || [];
          }
        })
        .catch(() => {});
    },
    formatTime(t) {
      const d = new Date(t);
      const pad = (n) => String(n).padStart(2, "0");
      return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(
        d.getSeconds()
      )}`;
    },
    async copyText(text) {
      if (!text) return;
      try {
        if (window.isSecureContext && navigator.clipboard?.writeText) {
          await navigator.clipboard.writeText(text);
        } else {
          const textarea = document.createElement("textarea");
          textarea.value = text;
          textarea.setAttribute("readonly", "");
          textarea.style.position = "fixed";
          textarea.style.opacity = "0";
          document.body.appendChild(textarea);
          textarea.select();
          const copied = document.execCommand("copy");
          document.body.removeChild(textarea);
          if (!copied) throw new Error("Copy command failed");
        }
        this.$buefy.toast.open({
          message: this.$t("common.success"),
          type: "is-success",
          position: "is-top",
          duration: 1500,
          queue: false,
        });
      } catch (err) {
        this.$buefy.toast.open({
          message: `${this.$t("common.fail")}: ${err.message}`,
          type: "is-warning",
          position: "is-top",
          duration: 3000,
          queue: false,
        });
      }
    },
    openRouting(row) {
      this.$buefy.modal.open({
        parent: this,
        component: ModalRoutingRules,
        hasModalCard: true,
        props: { connection: connectionQuery(row) },
      });
    },
    openDetector(row) {
      this.$buefy.modal.open({
        parent: this,
        component: ModalDetectRule,
        hasModalCard: true,
        props: { connection: connectionQuery(row) },
      });
    },
    destHost(row) {
      const q = connectionQuery(row);
      return !q.ipBits && q.domain !== "localhost" ? q.domain : "";
    },
    openCreateRule(row) {
      const host = this.destHost(row);
      if (!host) return;
      // Create a suffix rule like "domain:example.com" for the DNS module.
      this.newRule.domains = "domain:" + host;
      this.newRule.outbound = this.outbounds.includes(row.outbound)
        ? row.outbound
        : row.outbound === "direct"
        ? "direct"
        : "proxy";
      this.showRuleDialog = true;
    },
    createRule() {
      if (
        this.creatingRule ||
        !this.newRule.domains.trim() ||
        !this.newRule.server.trim()
      ) {
        return;
      }
      this.creatingRule = true;
      this.$axios({ url: apiRoot + "/dnsRules", method: "get" })
        .then((res) => {
          if (
            !res.data ||
            res.data.code !== "SUCCESS" ||
            !Array.isArray(res.data.data?.rules)
          ) {
            this.$buefy.toast.open({
              message: res.data?.message || this.$t("common.fail"),
              type: "is-warning",
              position: "is-top",
              duration: 5000,
              queue: false,
            });
            return null;
          }
          const rules = res.data.data.rules.slice();
          rules.push({
            server: this.newRule.server.trim(),
            domains: this.newRule.domains.trim(),
            outbound: this.newRule.outbound,
          });
          return this.$axios({
            url: apiRoot + "/dnsRules",
            method: "put",
            data: rules,
          }).then((res2) => {
            handleResponse(res2, this, () => {
              this.$buefy.toast.open({
                message: this.$t("common.success"),
                type: "is-success",
                position: "is-top",
                duration: 3000,
                queue: false,
              });
              this.showRuleDialog = false;
            });
          });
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
          this.creatingRule = false;
        });
    },
  },
};
</script>

<style lang="scss" scoped>
.conn-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.75rem;
}

.conn-note {
  color: var(--va-text-muted);
  font-size: 0.8rem;
}

.dest-cell {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  color: var(--va-link);
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: pointer;
}

.dest-cell:focus-visible {
  outline: 2px solid var(--va-primary);
  outline-offset: 2px;
}

@media screen and (max-width: 600px) {
  .modal-card {
    width: calc(100vw - 1rem);
    max-width: calc(100vw - 1rem) !important;
  }

  .conn-toolbar .control {
    width: 100%;
    max-width: none !important;
  }

  .conn-note {
    flex-basis: 100%;
  }
}
.conn-actions {
  display: flex;
  gap: 0.3rem;
  flex-wrap: wrap;
}
</style>
