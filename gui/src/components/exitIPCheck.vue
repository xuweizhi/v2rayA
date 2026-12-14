<template>
  <div :class="which ? 'modal-card exit-modal' : 'exit-panel'">
    <header v-if="which" class="modal-card-head">
      <p class="modal-card-title">{{ $t("exitIP.title") }}</p>
      <button
        type="button"
        class="delete"
        :aria-label="$t('operations.close')"
        @click="$emit('close')"
      />
    </header>
    <section :class="{ 'modal-card-body': which }">
      <strong v-if="which">#{{ which.id }} · {{ nodeName }}</strong>
      <p v-if="target">{{ $t("exitIP.note", { target }) }}</p>
      <div v-if="result" class="exit-result" aria-live="polite">
        <strong>{{ result.ip }}</strong> {{ result.region }}
        <p>
          {{ result.path }} · {{ new Date(result.measuredAt).toLocaleString() }}
        </p>
        <p v-if="result.singleConnection" class="has-text-warning-dark">
          {{ $t("exitIP.once") }}
        </p>
      </div>
      <p v-if="error" class="has-text-danger" role="alert">{{ error }}</p>
    </section>
    <footer :class="{ 'modal-card-foot flex-end': which }">
      <b-button v-if="which" @click="$emit('close')">{{
        $t("operations.close")
      }}</b-button>
      <b-button
        v-if="target"
        type="is-info"
        :size="which ? undefined : 'is-small'"
        :loading="loading"
        :disabled="loading || stale"
        @click="run"
      >
        {{ $t("exitIP.run") }}
      </b-button>
    </footer>
  </div>
</template>
<script>
import axios from "axios";

export default {
  name: "ExitIPCheck",
  props: {
    which: { type: Object, default: null },
    nodeName: { type: String, default: "" },
    revision: { type: String, default: "" },
    outbound: { type: String, default: "" },
  },
  data: () => ({
    target: "",
    result: null,
    loading: false,
    error: "",
    stale: false,
  }),
  async created() {
    try {
      const { data } = await this.$axios.get(apiRoot + "/diagnosticTargets");
      this.target = data.data?.exitIP;
      if (!this.target) this.error = this.$t("exitIP.exit_config");
    } catch {
      this.error = this.$t("common.fail");
    }
  },
  beforeDestroy() {
    this._request?.cancel();
  },
  methods: {
    async run() {
      if (!this.target || this.loading || this.stale) return;
      this.result = null;
      this.loading = true;
      this.error = "";
      const source = (this._request = axios.CancelToken.source());
      try {
        const body = this.which
          ? { which: this.which, revision: this.revision }
          : { outbound: this.outbound };
        const { data } = await this.$axios.post(apiRoot + "/exitIP", body, {
          timeout: 25000,
          cancelToken: source.token,
        });
        if (data.code === "SUCCESS") {
          this.result = data.data;
        } else if (data.message === "preview_changed") {
          this.stale = true;
          this.error = this.$t("checks.changed");
          this.$emit("refresh");
        } else if (data.message?.includes("probe busy")) {
          this.error = this.$t("udpTest.busy");
        } else {
          const key = "exitIP." + data.message;
          this.error = this.$te(key)
            ? this.$t(key)
            : this.$t("exitIP.exit_connection");
        }
      } catch (e) {
        if (!axios.isCancel(e)) this.error = this.$t("exitIP.exit_connection");
      } finally {
        this.loading = false;
      }
    },
  },
};
</script>
<style scoped>
.exit-modal {
  width: min(35rem, calc(100vw - 2rem));
  margin: auto;
}
.exit-panel {
  margin: 1rem 0;
  padding: 0.8rem 0;
  border-top: 1px solid var(--va-border);
  font-size: 0.92rem;
}
.exit-panel footer {
  margin-top: 0.6rem;
}
.exit-result {
  margin: 0.8rem 0;
  padding: 0.7rem;
  border-radius: var(--va-radius-sm);
  background: var(--va-surface-subtle);
}
.exit-result strong {
  font-size: 1.1rem;
}
section {
  overflow-wrap: anywhere;
}
</style>
