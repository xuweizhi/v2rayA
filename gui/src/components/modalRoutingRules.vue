<template>
  <div
    class="modal-card routing-editor"
    :dir="$i18n.locale === 'fa' ? 'rtl' : undefined"
  >
    <header class="modal-card-head">
      <p class="modal-card-title">{{ $t("routingRules.title") }}</p>
      <button
        type="button"
        class="delete"
        :disabled="protectDraft"
        :aria-label="$t('operations.close')"
        @click="$parent.close()"
      />
    </header>
    <section
      ref="body"
      class="modal-card-body"
      :inert="editingDisabled ? '' : null"
      :aria-busy="String(editingDisabled)"
    >
      <p class="help rr-note">{{ $t("routingRules.note") }}</p>
      <div v-if="loaded && !rules.length" class="va-empty-state">
        {{ $t("ruleOrder.empty") }}
      </div>
      <fieldset
        v-for="(rule, index) in rules"
        :key="rule.key"
        :disabled="editingDisabled"
        :data-rule="rule.key"
        class="card rr-card"
        :class="{ 'rr-inactive': !rule.enabled }"
      >
        <div class="card-content">
          <div class="rr-head">
            <strong>#{{ index + 1 }}</strong>
            <b-checkbox v-model="rule.enabled" size="is-small">
              {{ $t("routingRules.enabled") }}
            </b-checkbox>
            <span class="rr-outbound" dir="auto"
              >→ {{ rule.outbound || $t("routingRules.selectOutbound") }}</span
            >
            <b-button
              class="rr-toggle"
              :aria-label="
                $t(
                  rule.expanded
                    ? 'routingRules.collapse'
                    : 'routingRules.expand'
                )
              "
              size="is-small"
              :aria-expanded="String(rule.expanded)"
              :aria-controls="'rr-fields-' + rule.key"
              :icon-left="rule.expanded ? 'chevron-up' : 'chevron-down'"
              @click="rule.expanded = !rule.expanded"
              >{{
                $t(
                  rule.expanded
                    ? "routingRules.collapse"
                    : "routingRules.expand"
                )
              }}</b-button
            >
          </div>
          <p class="rr-summary" dir="auto">{{ summary(rule) }}</p>
          <p v-if="rule.legacyNetwork && !rule.enabled" class="help is-warning">
            {{ $t("routingRules.legacyNetwork") }}
          </p>
          <p v-if="matchesBoth(rule)" class="help rr-both">
            {{ $t("routingRules.bothRequired") }}
          </p>

          <div
            v-if="rule.expanded"
            :id="'rr-fields-' + rule.key"
            class="rr-editor"
          >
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

            <div class="rr-toolbar">
              <div data-field="outbound">
                <b-field
                  :label="$t('connections.outbound')"
                  label-position="on-border"
                >
                  <b-select
                    v-model="rule.outbound"
                    expanded
                    :aria-label="$t('connections.outbound')"
                  >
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
              </div>
              <div class="select" data-field="add">
                <select
                  :aria-label="$t('routingRules.addCondition')"
                  @change="addCondition(rule, $event.target)"
                >
                  <option value="" disabled selected>
                    {{ $t("routingRules.addCondition") }}
                  </option>
                  <option
                    v-for="field in fields"
                    :key="field.key"
                    :value="field.key"
                  >
                    {{ $t(field.label) }}
                  </option>
                </select>
              </div>
              <b-button
                size="is-small"
                :aria-pressed="String(rule.showAll)"
                @click="rule.showAll = !rule.showAll"
                >{{
                  $t(
                    rule.showAll
                      ? "routingRules.hideEmpty"
                      : "routingRules.showAll"
                  )
                }}</b-button
              >
            </div>
            <div v-if="visibleFields(rule).length" class="rr-fields">
              <div
                v-for="field in visibleFields(rule)"
                :key="field.key"
                :data-field="field.key"
                class="rr-field"
              >
                <div class="rr-label">
                  <label :for="'rr-' + rule.key + '-' + field.key">
                    {{ $t(field.editor || field.label) }}
                  </label>
                  <button
                    type="button"
                    class="button is-text is-small"
                    :aria-label="
                      $t('routingRules.remove', { field: $t(field.label) })
                    "
                    @click="removeCondition(rule, field.key)"
                  >
                    {{ $t("routingRules.removeShort") }}
                  </button>
                </div>
                <b-input
                  v-if="field.editor"
                  :id="'rr-' + rule.key + '-' + field.key"
                  v-model="rule[field.key]"
                  type="textarea"
                  dir="ltr"
                  rows="2"
                  :placeholder="placeholder(field.key)"
                  custom-class="code-font"
                />
                <b-select
                  v-else-if="field.key === 'inboundTag'"
                  :id="'rr-' + rule.key + '-' + field.key"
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
                <b-input
                  v-else-if="field.key === 'port'"
                  :id="'rr-' + rule.key + '-' + field.key"
                  v-model="rule.port"
                  dir="ltr"
                  placeholder="443 / 1000-2000"
                />
                <b-select
                  v-else
                  :id="'rr-' + rule.key + '-' + field.key"
                  v-model="rule.network"
                  expanded
                >
                  <option value="">{{ $t("routingRules.any") }}</option>
                  <option
                    v-for="network in networks(rule)"
                    :key="network"
                    :value="network"
                  >
                    {{ network.toUpperCase().split(",").join(" + ") }}
                  </option>
                </b-select>
              </div>
            </div>
            <div
              v-if="removedFields(rule).length"
              class="rr-undo"
              aria-live="polite"
            >
              <b-button
                v-for="field in removedFields(rule)"
                :key="field.key"
                size="is-small"
                icon-left="undo"
                :aria-label="
                  $t('routingRules.undo', { field: $t(field.label) })
                "
                @click="restoreCondition(rule, field.key)"
              >
                {{ $t("routingRules.undo", { field: $t(field.label) }) }}
              </b-button>
            </div>
          </div>
          <div class="rr-actions">
            <b-button
              v-for="action in orderActions"
              :key="action.label"
              size="is-small"
              :icon-left="action.icon"
              :disabled="
                action.delta === 1 ? index === rules.length - 1 : index === 0
              "
              :aria-label="$t(action.label)"
              :title="$t(action.label)"
              @click="
                moveRule(
                  index,
                  action.delta ? index + action.delta + 1 : 1,
                  $event.currentTarget
                )
              "
            />
            <b-button
              size="is-small"
              :aria-expanded="String(moving === rule)"
              @click="toggleMove(rule)"
              >{{ $t("routingRules.moveTo") }}</b-button
            >
            <b-button
              class="rr-delete"
              type="is-danger"
              outlined
              size="is-small"
              @click="deleteRule(index)"
              >{{ $t("operations.delete") }}</b-button
            >
          </div>
          <div v-if="moving === rule" class="rr-move" data-field="position">
            <label :for="'rr-position-' + rule.key">{{
              $t("routingRules.position", { count: rules.length })
            }}</label>
            <input
              :id="'rr-position-' + rule.key"
              v-model="rule.position"
              class="input is-small"
              inputmode="numeric"
              :aria-invalid="String(rule.invalidPosition)"
              @input="rule.invalidPosition = false"
              @keydown.enter.prevent="moveRule(index, rule.position)"
            />
            <b-button
              size="is-small"
              type="is-info"
              @click="moveRule(index, rule.position)"
            >
              {{ $t("routingRules.move") }}
            </b-button>
            <p v-if="rule.invalidPosition" class="help is-danger" role="alert">
              {{ $t("routingRules.positionError", { count: rules.length }) }}
            </p>
          </div>
        </div>
      </fieldset>
      <b-button
        ref="add"
        size="is-small"
        :disabled="editingDisabled"
        icon-left="plus"
        :aria-label="$t('dns.addRule')"
        @click="addRule"
      >
        {{ $t("dns.addRule") }}
      </b-button>
    </section>
    <p v-if="currentError" role="alert" class="rr-error">{{ currentError }}</p>
    <footer class="modal-card-foot flex-end">
      <b-button
        v-if="conflict || (!loaded && error)"
        :disabled="saving || loading"
        @click="requestReload"
        >{{ $t("routingRules.reload") }}</b-button
      >
      <b-button :disabled="protectDraft" @click="$parent.close()">{{
        $t("operations.cancel")
      }}</b-button>
      <b-button
        type="is-primary"
        :loading="saving"
        :disabled="editingDisabled || conflict"
        @click="save"
        >{{ $t("operations.saveApply") }}</b-button
      >
    </footer>
  </div>
</template>

<script>
import {
  fields,
  entries,
  editRule,
  visibleFields,
  revealField,
  removeField,
  undoRemoval,
  serialize,
  summarize,
  firstProblem,
  validationTarget,
  moveTo,
} from "@/assets/js/routingRuleEditor.mjs";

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
    loading: false,
    moving: null,
    fields,
    orderActions: [
      { label: "routingRules.top", icon: "arrow-collapse-up", delta: 0 },
      { label: "ruleOrder.moveUp", icon: "arrow-up", delta: -1 },
      { label: "ruleOrder.moveDown", icon: "arrow-down", delta: 1 },
    ],
    saving: false,
    conflict: false,
    error: "",
    rejected: null,
    connectionDraft: null,
  }),
  computed: {
    editingDisabled() {
      return !this.loaded || this.saving;
    },
    protectDraft() {
      return this.saving || (this.loading && this.rules.length > 0);
    },
    currentError() {
      if (!this.rejected) return this.error;
      // A field error describes one submitted rule at one position. Keep
      // revision conflicts visible until an explicit reload, even after edits.
      const { index, rule, value } = this.rejected;
      return this.rules[index] === rule &&
        JSON.stringify(serialize(rule)) === value
        ? this.error
        : "";
    },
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
        {
          field: "port",
          label: "routingRules.thisPort",
          value: q.port ? String(q.port) : "",
        },
        {
          field: "network",
          label: "routingRules.thisNetwork",
          value: q.network,
        },
      ].filter((h) => h.value);
    },
  },
  watch: {
    protectDraft(value) {
      this.$emit("busy", value);
    },
  },
  created() {
    this.load();
  },
  methods: {
    visibleFields,
    editRule(r, expanded = false) {
      return editRule(r, ++this.keySequence, expanded);
    },
    requestReload() {
      if (!this.conflict) return this.load(true);
      this.$buefy.dialog.confirm({
        message: this.$t("routingRules.conflict"),
        confirmText: this.$t("routingRules.reload"),
        cancelText: this.$t("operations.cancel"),
        onConfirm: () => this.load(true),
      });
    },
    async load(reload = false) {
      if (this.saving || this.loading) return;
      this.loading = true;
      const draft = this.rules.includes(this.connectionDraft)
        ? this.connectionDraft
        : null;
      const wasLoaded = this.loaded;
      this.loaded = false;
      this.error = "";
      this.rejected = null;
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
        this.rules = (data.rules || []).map((r) => this.editRule(r));
        this.moving = null;
        this.revision = data.revision;
        if (this.connection && (!reload || draft || !wasLoaded)) {
          const q = this.connection;
          const alias = data.outboundAliases?.[q.outbound];
          this.connectionDraft =
            draft ||
            this.editRule(
              {
                domain: !q.ipBits && q.domain ? ["full:" + q.domain] : [],
                ip: q.ipBits ? [q.domain + "/" + q.ipBits] : [],
                outbound: this.outbounds.includes(q.outbound)
                  ? q.outbound
                  : this.outbounds.includes(alias)
                  ? alias
                  : "",
              },
              true
            );
          this.connectionDraft.expanded = true;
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
      } finally {
        this.loading = false;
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
      } else rule[field] = checked ? String(value) : "";
      if (checked) revealField(rule, field);
    },
    availableTags(rule) {
      return [
        ...new Set([
          ...this.inbounds,
          ...(rule.originalTags || []),
          ...rule.inboundTag,
        ]),
      ];
    },
    availableOutbounds(rule) {
      return [
        ...new Set(
          [...this.outbounds, rule.originalOutbound, rule.outbound].filter(
            Boolean
          )
        ),
      ];
    },
    summary(rule) {
      return summarize(
        rule,
        (key, params) => this.$t(key, params),
        this.$i18n.locale === "fa"
      );
    },
    matchesBoth(rule) {
      const item = serialize(rule);
      return !!(item.domain && item.ip);
    },
    networks(rule) {
      return [
        ...new Set(["tcp", "udp", "tcp,udp", rule.network].filter(Boolean)),
      ];
    },
    placeholder(key) {
      if (key === "ipText") return "192.0.2.0/24";
      if (key === "sourceText") return "192.0.2.8";
      return this.$t("routingRules.domainPlaceholder");
    },
    focus(rule, field = "", previous = null) {
      this.$nextTick(() => {
        const card = this.$refs.body?.querySelector(
          '[data-rule="' + rule.key + '"]'
        );
        if (!card) return;
        const container = card.querySelector('[data-field="' + field + '"]');
        const target =
          previous && card.contains(previous) && !previous.disabled
            ? previous
            : container?.querySelector("select, textarea, input") ||
              card.querySelector(".rr-toggle");
        target?.focus({ preventScroll: true });
        target?.scrollIntoView({ block: "nearest" });
      });
    },
    addCondition(rule, select) {
      const key = select.value;
      select.value = "";
      if (!key) return;
      revealField(rule, key);
      this.focus(rule, key);
    },
    removedFields(rule) {
      return fields.filter(({ key }) => rule.removed[key] && !rule[key].length);
    },
    removeCondition(rule, key) {
      removeField(rule, key);
      this.focus(rule, "add");
    },
    restoreCondition(rule, key) {
      undoRemoval(rule, key);
      this.focus(rule, key);
    },
    addRule() {
      const rule = this.editRule({}, true);
      this.rules.push(rule);
      this.focus(rule, "add");
    },
    deleteRule(index) {
      const [removed] = this.rules.splice(index, 1);
      if (this.moving === removed) this.moving = null;
      if (this.connectionDraft === removed) this.connectionDraft = null;
      const next = this.rules[index] || this.rules[index - 1];
      if (next) this.focus(next);
      else this.$nextTick(() => this.$refs.add?.$el.focus());
    },
    toggleMove(rule) {
      this.moving = this.moving === rule ? null : rule;
      rule.position = "";
      rule.invalidPosition = false;
      if (this.moving) this.focus(rule, "position");
    },
    moveRule(index, position, previous) {
      const rule = this.rules[index];
      if (!moveTo(this.rules, index, position)) {
        rule.invalidPosition = true;
        return this.focus(rule, "position");
      }
      this.moving = null;
      this.focus(rule, "", previous);
    },
    showProblem(problem) {
      if (!problem) return;
      const { index, field } = problem;
      const rule = this.rules[index];
      if (!rule) return;
      this.rejected = { index, rule, value: JSON.stringify(serialize(rule)) };
      rule.expanded = true;
      if (fields.some((f) => f.key === field)) revealField(rule, field);
      this.focus(rule, field);
    },
    async save() {
      if (this.saving || !this.loaded || this.conflict) return;
      this.error = "";
      this.rejected = null;
      const rules = this.rules.map(serialize);
      const problem = firstProblem(rules);
      if (problem) {
        this.error =
          "#" +
          (problem.index + 1) +
          " " +
          this.$t(
            problem.field === "outbound"
              ? "routingRules.selectOutbound"
              : "routingRules.requireCondition"
          );
        this.showProblem(problem);
        return;
      }
      this.saving = true;
      try {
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
        if (!this.conflict) this.showProblem(validationTarget(this.error));
      } finally {
        this.saving = false;
      }
    },
  },
};
</script>

<style scoped>
.routing-editor {
  width: min(800px, calc(100vw - 2rem));
  max-height: calc(100dvh - 2rem);
  margin: auto;
  text-align: start;
}
.rr-card {
  min-inline-size: 0;
  border: 0;
  margin: 0;
  padding: 0;
}
.rr-note,
.rr-card {
  margin-bottom: 0.85rem;
}
.rr-card .card-content {
  padding: 0.9rem 1rem;
}
.rr-head,
.rr-actions,
.rr-label,
.rr-shortcuts,
.rr-undo,
.rr-move {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.4rem;
}
.rr-head {
  gap: 0.6rem;
}
.rr-outbound {
  flex: 1 1 5rem;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.rr-summary {
  text-align: start;
  margin-top: 0.5rem;
  font-size: 0.9rem;
  line-height: 1.55;
  overflow-wrap: anywhere;
}
.rr-inactive .rr-summary {
  color: var(--va-text-muted);
}
.rr-both {
  color: var(--va-text-muted);
}
.rr-editor {
  margin: 0.8rem 0;
  padding-top: 0.85rem;
  border-top: 1px solid var(--va-border);
}
.rr-actions,
.rr-move,
.rr-undo {
  margin-top: 0.7rem;
}
.rr-delete {
  margin-inline-start: auto;
}
.rr-shortcuts {
  margin: 0 0 1.1rem;
  overflow-wrap: anywhere;
}
.rr-toolbar,
.rr-fields {
  display: grid;
  gap: 0.65rem;
}
.rr-toolbar {
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
  align-items: center;
}
.rr-toolbar .select select {
  width: 100%;
}
.rr-fields {
  grid-template-columns: repeat(2, minmax(0, 1fr));
  margin-top: 0.65rem;
}
.rr-field:only-child {
  grid-column: 1 / -1;
}
.rr-label {
  justify-content: space-between;
  font-size: 0.85rem;
  font-weight: 600;
  margin-bottom: 0.2rem;
}
.rr-move .input {
  width: 5rem;
}
.rr-move label {
  font-size: 0.82rem;
}
.rr-error {
  padding: 0.55rem 1rem;
  background: var(--va-surface, white);
  color: var(--va-danger, #ad4036);
  max-height: 20vh;
  overflow: auto;
  overflow-wrap: anywhere;
}
.routing-editor .modal-card-foot {
  flex-wrap: wrap;
  gap: 0.5rem;
}
@media (max-width: 580px) {
  .rr-fields,
  .rr-toolbar {
    grid-template-columns: minmax(0, 1fr);
  }
  .rr-card .card-content,
  .routing-editor .modal-card-body,
  .routing-editor .modal-card-foot {
    padding: 0.65rem;
  }
  .rr-head {
    gap: 0.35rem;
  }
  .rr-outbound {
    flex-basis: 100%;
    order: 1;
  }
  .rr-toggle {
    margin-inline-start: auto;
  }
  .rr-actions {
    gap: 0.25rem;
  }
  .routing-editor .modal-card-foot .button,
  .rr-undo .button {
    height: auto;
    white-space: normal;
    margin: 0;
  }
}
</style>
