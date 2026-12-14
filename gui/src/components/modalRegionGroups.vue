<template>
  <div class="modal-card region-dialog">
    <header class="modal-card-head">
      <p class="modal-card-title">{{ $t("regions.title") }}</p>
      <button
        type="button"
        class="delete"
        :disabled="saving"
        :aria-label="$t('operations.close')"
        @click="$emit('close')"
      />
    </header>
    <section class="modal-card-body">
      <p class="help">
        {{ $t("regions.description", { count: subscriptionIDs.length }) }}
      </p>
      <b-field :label="$t('regions.prefix')">
        <b-input
          v-model="prefix"
          :disabled="saving"
          maxlength="64"
          :has-counter="false"
          placeholder="Asia-"
          @keyup.native.enter="load"
        />
        <p class="control">
          <b-button
            icon-left="refresh"
            :loading="loading"
            :disabled="saving"
            @click="load"
            >{{ $t("regions.preview") }}</b-button
          >
        </p>
      </b-field>
      <b-message
        v-if="error"
        type="is-warning"
        :closable="false"
        size="is-small"
        >{{ error }}</b-message
      >
      <template v-if="preview">
        <div class="region-list">
          <label
            v-for="item in options"
            :key="item.code"
            class="region-row"
            :class="{ 'is-unavailable': !eligible(item) }"
          >
            <input
              v-model="selected"
              type="checkbox"
              :value="item.code"
              :disabled="!eligible(item) || saving"
            />
            <span>
              <strong>{{ item.name }}</strong> ·
              {{ $t("regions." + item.code) }}
              <span v-if="item.conflict" class="tag is-warning">{{
                $t("regions.exists")
              }}</span>
              <small v-if="item.examples.length">{{
                item.examples.join(" / ")
              }}</small>
            </span>
            <span class="tag">{{ item.matched }}</span>
          </label>
        </div>
        <details v-for="k in ['multiple', 'unmatched', 'excluded']" :key="k">
          <summary>{{ $t("regions." + k) }} ({{ preview[k].count }})</summary>
          <p v-for="(sample, i) in preview[k].examples" :key="i">
            {{ sample }}
          </p>
        </details>
      </template>
    </section>
    <footer class="modal-card-foot">
      <p aria-live="polite">
        {{ selectedNames.join(", ") || $t("regions.none") }}
      </p>
      <b-button
        type="is-primary"
        :loading="saving"
        :disabled="!preview || !selected.length || loading"
        @click="save"
        >{{ $t("regions.create", { count: selected.length }) }}</b-button
      >
    </footer>
  </div>
</template>
<script>
export default {
  name: "ModalRegionGroups",
  props: { subscriptionIDs: { type: Array, required: true } },
  data: () => ({
    prefix: "",
    preview: null,
    selected: [],
    loading: false,
    saving: false,
    error: "",
    sequence: 0,
  }),
  computed: {
    options() {
      return (this.preview?.regions || [])
        .slice()
        .sort(
          (a, b) =>
            Number(this.eligible(b)) - Number(this.eligible(a)) ||
            b.matched - a.matched
        );
    },
    selectedNames() {
      return this.options
        .filter((o) => this.selected.includes(o.code))
        .map((o) => o.name);
    },
  },
  watch: {
    prefix() {
      this.sequence++;
      this.preview = null;
      this.selected = [];
      this.loading = false;
      this.error = "";
    },
  },
  created() {
    this.load();
  },
  beforeDestroy() {
    this.sequence++;
  },
  methods: {
    eligible(o) {
      return !o.conflict && o.matched > 0;
    },
    request() {
      return {
        subscriptionIDs: this.subscriptionIDs,
        prefix: this.prefix.trim(),
      };
    },
    failure(message) {
      if (message === "preview_changed") {
        this.preview = null;
        this.selected = [];
        this.error = this.$t("regions.changed");
      } else {
        this.error = message || this.$t("regions.failed");
      }
    },
    async load() {
      if (this.saving) return;
      const seq = ++this.sequence;
      this.loading = true;
      this.preview = null;
      this.selected = [];
      this.error = "";
      try {
        const { data } = await this.$axios.post(
          apiRoot + "/outboundRegionPreview",
          this.request()
        );
        if (seq !== this.sequence) return;
        if (data.code !== "SUCCESS") return this.failure(data.message);
        this.preview = data.data;
        this.selected = this.options.filter(this.eligible).map((o) => o.code);
      } catch {
        if (seq === this.sequence) this.failure();
      } finally {
        if (seq === this.sequence) this.loading = false;
      }
    },
    async save() {
      if (this.saving || !this.preview || !this.selected.length) return;
      this.saving = true;
      this.error = "";
      try {
        const { data } = await this.$axios.post(
          apiRoot + "/outboundRegionGroups",
          {
            ...this.request(),
            revision: this.preview.revision,
            regions: this.selected,
          }
        );
        if (data.code !== "SUCCESS") return this.failure(data.message);
        this.$emit("saved", data.data.created);
        this.$emit("close");
      } catch {
        this.failure();
      } finally {
        this.saving = false;
      }
    },
  },
};
</script>
<style scoped>
.region-dialog {
  width: min(42rem, calc(100vw - 2rem));
  margin: auto;
}
.region-list {
  margin: 1rem 0;
}
.region-row {
  display: grid;
  grid-template-columns: auto 1fr auto;
  align-items: center;
  gap: 0.75rem;
  padding: 0.55rem 0;
  cursor: pointer;
  border-bottom: 1px solid rgba(128, 128, 128, 0.2);
}
.is-unavailable {
  opacity: 0.7;
  cursor: default;
}
.region-row small {
  display: block;
  overflow-wrap: anywhere;
}
summary {
  cursor: pointer;
  padding: 0.3rem 0;
}
.modal-card-foot p {
  flex: 1;
  margin-right: 0.75rem;
  font-size: 0.85rem;
  overflow-wrap: anywhere;
}
.modal-card-foot,
.region-dialog {
  overflow-wrap: anywhere;
}
</style>
