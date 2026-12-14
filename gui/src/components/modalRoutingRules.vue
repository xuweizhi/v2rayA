<template>
  <div class="modal-card routing-editor">
    <header class="modal-card-head">
      <p class="modal-card-title">{{ $t("routingRules.title") }}</p>
      <button
        type="button"
        class="delete"
        :aria-label="$t('operations.close')"
        @click="$parent.close()"
      ></button>
    </header>
    <section ref="body" class="modal-card-body">
      <p class="help rr-note">{{ $t("routingRules.note") }}</p>
      <div v-if="loaded && !rules.length" class="va-empty-state">
        {{ $t("ruleOrder.empty") }}
      </div>
      <div v-for="(rule, index) in rules" :key="rule.key" class="card rr-card">
        <div class="card-content">
          <div class="rr-head">
            <strong>#{{ index + 1 }}</strong>
            <b-checkbox v-model="rule.enabled" size="is-small">{{
              $t("routingRules.enabled")
            }}</b-checkbox>
            <div class="buttons are-small">
              <b-button
                size="is-small"
                icon-left="arrow-up"
                :disabled="index === 0"
                :title="$t('ruleOrder.moveUp')"
                :aria-label="$t('ruleOrder.moveUp')"
                @click="moveRule(index, -1)"
              />
              <b-button
                size="is-small"
                icon-left="arrow-down"
                :disabled="index === rules.length - 1"
                :title="$t('ruleOrder.moveDown')"
                :aria-label="$t('ruleOrder.moveDown')"
                @click="moveRule(index, 1)"
              />
              <b-button
                type="is-danger"
                outlined
                size="is-small"
                @click="rules.splice(index, 1)"
                >{{ $t("operations.delete") }}</b-button
              >
            </div>
          </div>
          <p v-if="rule.legacyNetwork && !rule.enabled" class="help is-warning">
            {{ $t("routingRules.legacyNetwork") }}
          </p>
          <div v-if="rule === connectionDraft" class="rr-shortcuts">
            <label v-for="hint in hints" :key="hint.field" class="checkbox">
              <input
                type="checkbox"
                :checked="hasHint(rule, hint)"
                @change="setHint(rule, hint, $event.target.checked)"
              />
              {{ $t(hint.label) }} <code>{{ hint.value }}</code>
            </label>
          </div>
          <div class="rr-fields">
            <b-field
              :label="$t('routingRules.domains')"
              label-position="on-border"
            >
              <b-input
                v-model="rule.domainText"
                type="textarea"
                rows="2"
                :placeholder="$t('routingRules.domainPlaceholder')"
                custom-class="code-font"
              />
            </b-field>
            <b-field :label="$t('routingRules.ips')" label-position="on-border">
              <b-input
                v-model="rule.ipText"
                type="textarea"
                rows="2"
                placeholder="192.0.2.0/24"
                custom-class="code-font"
              />
            </b-field>
            <b-field
              :label="$t('routingRules.sources')"
              label-position="on-border"
            >
              <b-input
                v-model="rule.sourceText"
                type="textarea"
                rows="2"
                placeholder="192.0.2.8"
                custom-class="code-font"
              />
            </b-field>
            <b-field
              :label="$t('detectRule.inbound')"
              label-position="on-border"
            >
              <b-select
                v-model="rule.inboundTag"
                multiple
                expanded
                :native-size="3"
              >
                <option
                  v-for="tag in availableTags(rule)"
                  :key="tag"
                  :value="tag"
                >
                  {{ tag }}
                </option>
              </b-select>
            </b-field>
          </div>
          <div class="rr-selects">
            <b-field
              :label="$t('connections.outbound')"
              label-position="on-border"
            >
              <b-select v-model="rule.outbound" expanded>
                <option disabled value="">
                  {{ $t("routingRules.selectOutbound") }}
                </option>
                <option
                  v-for="out in availableOutbounds(rule)"
                  :key="out"
                  :value="out"
                >
                  {{ out }}
                </option>
              </b-select>
            </b-field>
            <b-field :label="$t('detectRule.port')" label-position="on-border"
              ><b-input v-model="rule.port" placeholder="443 / 1000-2000"
            /></b-field>
            <b-field
              :label="$t('detectRule.network')"
              label-position="on-border"
            >
              <b-select v-model="rule.network" expanded
                ><option value="">{{ $t("routingRules.any") }}</option>
                <option value="tcp">TCP</option>
                <option value="udp">UDP</option>
                <option value="tcp,udp">TCP + UDP</option>
              </b-select>
            </b-field>
          </div>
          <p v-if="rule === connectionDraft" class="help code-font">
            {{ summary(rule) }}
          </p>
        </div>
      </div>
      <b-button
        size="is-small"
        :disabled="!loaded"
        icon-left="plus"
        @click="addRule"
        >{{ $t("dns.addRule") }}</b-button
      >
    </section>
    <p v-if="error" role="alert" class="rr-error">{{ error }}</p>
    <footer class="modal-card-foot flex-end">
      <b-button
        v-if="conflict || (!loaded && error)"
        :disabled="saving"
        @click="load(true)"
        >{{ $t("routingRules.reload") }}</b-button
      >
      <b-button @click="$parent.close()">{{
        $t("operations.cancel")
      }}</b-button>
      <b-button
        type="is-primary"
        :loading="saving"
        :disabled="!loaded || saving || conflict"
        @click="save"
        >{{ $t("operations.saveApply") }}</b-button
      >
    </footer>
  </div>
</template>

<script>
function entries(text, original = []) {
  if (text === original.join("\n")) return original;
  return text
    .split("\n")
    .flatMap((line) =>
      /^(regexp|dotless|keyword):/.test(line.trim()) ? [line] : line.split(",")
    )
    .map((s) => s.trim())
    .filter(Boolean);
}

export default {
  name: "ModalRoutingRules",
  props: { connection: { type: Object, default: null } },
  data: () => ({
    rules: [],
    outbounds: [],
    inbounds: [],
    aliases: {},
    revision: "",
    keySequence: 0,
    loaded: false,
    saving: false,
    conflict: false,
    error: "",
    connectionDraft: null,
  }),
  computed: {
    hints() {
      if (!this.connection) return [];
      const q = this.connection;
      const tag = this.aliases[q.inbound] || q.inbound;
      return [
        {
          field: "sourceText",
          label: "routingRules.thisSource",
          value: q.sourceIP,
        },
        {
          field: "inboundTag",
          label: "routingRules.thisInbound",
          value: this.inbounds.includes(tag) ? tag : "",
        },
        { field: "port", label: "routingRules.thisPort", value: q.port },
        {
          field: "network",
          label: "routingRules.thisNetwork",
          value: q.network,
        },
      ].filter((h) => h.value);
    },
  },
  created() {
    this.load();
  },
  methods: {
    editRule(r) {
      const legacyNetwork =
        r.enabled == null &&
        !!r.network &&
        !r.port &&
        !r.domain?.length &&
        !r.ip?.length &&
        !r.source?.length &&
        !r.inboundTag?.length;
      return {
        key: ++this.keySequence,
        legacyNetwork,
        enabled: r.enabled ?? !legacyNetwork,
        outbound: r.outbound ?? "proxy",
        domainText: (r.domain || []).join("\n"),
        ipText: (r.ip || []).join("\n"),
        sourceText: (r.source || []).join("\n"),
        inboundTag: [...(r.inboundTag || [])],
        port: r.port || "",
        network: r.network || "",
        originalEnabled: r.enabled,
        originalDomains: r.domain || [],
      };
    },
    async load(reload = false) {
      const draft = this.rules.includes(this.connectionDraft)
        ? this.connectionDraft
        : null;
      const wasLoaded = this.loaded;
      this.loaded = false;
      this.error = "";
      try {
        const [rulesRes, outsRes] = await Promise.all([
          this.$axios.get(apiRoot + "/routingRules"),
          this.$axios.get(apiRoot + "/outbounds"),
        ]);
        for (const { data } of [rulesRes, outsRes])
          if (data.code !== "SUCCESS") throw Error(data.message);
        const data = rulesRes.data.data;
        this.outbounds = [
          ...new Set([
            "direct",
            "block",
            "proxy",
            ...(outsRes.data.data.outbounds || []),
          ]),
        ];
        this.inbounds = data.inbounds || [];
        this.aliases = data.inboundAliases || {};
        this.rules = (data.rules || []).map(this.editRule);
        this.revision = data.revision;
        if (this.connection && (!reload || draft || !wasLoaded)) {
          const q = this.connection;
          const alias = data.outboundAliases?.[q.outbound];
          this.connectionDraft =
            draft ||
            this.editRule({
              domain: !q.ipBits && q.domain ? ["full:" + q.domain] : [],
              ip: q.ipBits ? [q.domain + "/" + q.ipBits] : [],
              outbound: this.outbounds.includes(q.outbound)
                ? q.outbound
                : this.outbounds.includes(alias)
                ? alias
                : "",
            });
          this.rules.push(this.connectionDraft);
          this.$nextTick(() => {
            this.$refs.body
              ?.querySelector(".rr-card:last-of-type")
              ?.scrollIntoView({ block: "start" });
          });
        }
        this.conflict = false;
        this.loaded = true;
      } catch (err) {
        this.error =
          err.response?.data?.message || err.message || this.$t("common.fail");
        this.loaded = wasLoaded;
      }
    },
    hasHint(rule, { field, value }) {
      if (field === "inboundTag") return rule.inboundTag.includes(value);
      if (field === "sourceText")
        return entries(rule.sourceText).includes(value);
      return rule[field] === value;
    },
    setHint(rule, { field, value }, checked) {
      if (field === "inboundTag" || field === "sourceText") {
        const list =
          field === "inboundTag" ? rule.inboundTag : entries(rule.sourceText);
        const next = list.filter((x) => x !== value);
        if (checked) next.push(value);
        rule[field] = field === "inboundTag" ? next : next.join("\n");
      } else rule[field] = checked ? value : "";
    },
    availableTags(rule) {
      return [...new Set([...this.inbounds, ...rule.inboundTag])];
    },
    availableOutbounds(rule) {
      return [...new Set([...this.outbounds, rule.outbound].filter(Boolean))];
    },
    summary(rule) {
      return (
        [
          rule.domainText,
          rule.ipText,
          rule.sourceText,
          ...rule.inboundTag,
          rule.port,
          rule.network,
        ]
          .filter(Boolean)
          .join(" · ") +
        " → " +
        (rule.outbound || "…")
      );
    },
    addRule() {
      this.rules.push(this.editRule({}));
    },
    moveRule(index, delta) {
      const [item] = this.rules.splice(index, 1);
      this.rules.splice(index + delta, 0, item);
    },
    serialize(rule) {
      const item = { outbound: rule.outbound };
      const domain = entries(rule.domainText, rule.originalDomains),
        ip = entries(rule.ipText),
        source = entries(rule.sourceText);
      if (domain.length) item.domain = domain;
      if (ip.length) item.ip = ip;
      if (source.length) item.source = source;
      if (rule.inboundTag.length) item.inboundTag = rule.inboundTag;
      if (rule.port.trim()) item.port = rule.port.trim();
      if (rule.network) item.network = rule.network;
      if (
        !rule.enabled ||
        rule.originalEnabled != null ||
        (item.network &&
          !item.domain &&
          !item.ip &&
          !item.port &&
          !item.source &&
          !item.inboundTag)
      )
        item.enabled = rule.enabled;
      return item;
    },
    async save() {
      this.saving = true;
      this.error = "";
      try {
        const rules = this.rules.map(this.serialize);
        const missing = rules.findIndex((rule) => !rule.outbound);
        if (missing >= 0)
          throw Error(
            "#" + (missing + 1) + " " + this.$t("routingRules.selectOutbound")
          );
        const { data } = await this.$axios.put(apiRoot + "/routingRules", {
          rules,
          revision: this.revision,
        });
        if (data.code !== "SUCCESS") throw Error(data.message);
        this.$buefy.toast.open({
          message: this.$t("common.success"),
          type: "is-success",
        });
        this.$parent.close();
      } catch (err) {
        this.conflict = err.response?.status === 409;
        this.error = this.conflict
          ? this.$t("routingRules.conflict")
          : err.response?.data?.message ||
            err.message ||
            this.$t("common.fail");
      } finally {
        this.saving = false;
      }
    },
  },
};
</script>

<style scoped>
.routing-editor {
  width: min(760px, calc(100vw - 2rem));
  margin: auto;
}
.rr-note,
.rr-card {
  margin-bottom: 0.85rem;
}
.rr-head,
.rr-shortcuts {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.65rem;
  margin-bottom: 0.85rem;
}
.rr-head .buttons {
  margin: 0 0 0 auto;
}
.rr-head .buttons .button {
  margin-bottom: 0;
}
.rr-fields,
.rr-selects {
  display: grid;
  gap: 0.65rem;
  margin-top: 0.85rem;
}
.rr-fields {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.rr-selects {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}
.rr-error {
  padding: 0.55rem 1rem;
  background: var(--va-surface, white);
  color: var(--va-danger, #ad4036);
}
@media (max-width: 580px) {
  .rr-fields,
  .rr-selects {
    grid-template-columns: 1fr;
  }
  .rr-card .card-content {
    padding: 0.8rem;
  }
}
</style>
