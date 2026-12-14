<template>
  <div class="modal-card udp-test">
    <header class="modal-card-head">
      <p class="modal-card-title">{{ $t("udpTest.title") }}</p>
      <button
        type="button"
        class="delete"
        :aria-label="$t('operations.close')"
        @click="close"
      />
    </header>
    <section class="modal-card-body">
      <p>{{ $t("udpTest.note") }}</p>
      <p v-if="target" class="target">
        <strong>{{ target.udpTarget }}</strong> · {{ target.udpDomain }} (A)
      </p>
      <p aria-live="polite">
        {{ $t("udpTest.count", { done, total: whiches.length }) }}
      </p>
      <progress
        v-if="running"
        class="progress is-primary is-small"
        :value="done"
        :max="whiches.length"
      />
      <b-message v-if="error" type="is-warning" :closable="false">{{
        error
      }}</b-message>
      <p v-if="skipped">{{ $t("udpTest.skipped", { n: skipped }) }}</p>
      <div v-for="(item, index) in visible" :key="index" class="result">
        <span>#{{ item.which.id }} · {{ item.name }}</span>
        <strong
          :class="
            item.state === 'passed' ? 'has-text-success' : 'has-text-danger'
          "
        >
          {{ $t("udpTest." + item.state) }}
          <span v-if="item.state === 'passed'">{{ item.latencyMs }} ms</span>
        </strong>
      </div>
      <b-pagination
        v-if="items.length > 20"
        :current.sync="page"
        :total="items.length"
        :per-page="20"
        size="is-small"
      />
    </section>
    <footer class="modal-card-foot flex-end">
      <b-button v-if="running" @click="cancel">{{
        $t("operations.cancel")
      }}</b-button>
      <template v-else>
        <b-button @click="close">{{ $t("operations.close") }}</b-button>
        <b-button type="is-primary" :disabled="!target || stale" @click="run">{{
          $t("udpTest.run")
        }}</b-button>
      </template>
    </footer>
  </div>
</template>
<script>
import axios from "axios";
import { locateServer } from "@/assets/js/utils";

export default {
  name: "ModalUDPTest",
  props: {
    view: { type: Object, required: true },
    whiches: { type: Array, required: true },
  },
  data: () => ({
    target: null,
    items: [],
    skipped: 0,
    done: 0,
    running: false,
    stale: false,
    error: "",
    page: 1,
  }),
  computed: {
    visible() {
      return this.items.slice((this.page - 1) * 20, this.page * 20);
    },
  },
  async created() {
    try {
      const { data } = await this.$axios.get(apiRoot + "/diagnosticTargets");
      if (!data.data?.udpTarget) throw new Error();
      this.target = data.data;
    } catch {
      this.error = this.$t("udpTest.failed");
    }
  },
  beforeDestroy() {
    this.cancel();
  },
  methods: {
    close() {
      this.cancel();
      this.$emit("close");
    },
    cancel() {
      this._request?.cancel();
    },
    async run() {
      if (this.running || this.stale || !this.target) return;
      this.running = true;
      this.items = [];
      this.page = 1;
      this.skipped = this.done = 0;
      this.error = "";
      const source = (this._request = axios.CancelToken.source());
      try {
        for (let i = 0; i < this.whiches.length; i += 32) {
          const batch = this.whiches.slice(i, i + 32);
          const { data } = await this.$axios.post(
            apiRoot + "/udpLatency",
            { whiches: batch, revision: this.view.revision },
            { timeout: 50000, cancelToken: source.token }
          );
          source.token.throwIfRequested();
          if (data.code !== "SUCCESS") {
            if (data.message === "preview_changed") {
              this.stale = true;
              this.error = this.$t("checks.changed");
              this.$emit("refresh");
            } else {
              this.error = this.$t(
                data.message?.includes("probe busy")
                  ? "udpTest.busy"
                  : "udpTest.failed"
              );
            }
            break;
          }
          for (const item of data.data.items) {
            const node = locateServer(this.view, item.which);
            this.items.push({ ...item, name: node?.name || node?.net });
          }
          this.skipped += data.data.skipped;
          this.done += batch.length;
        }
      } catch (e) {
        this.error = this.$t(
          axios.isCancel(e) ? "udpTest.cancelled" : "udpTest.failed"
        );
      } finally {
        this.running = false;
        this._request = null;
      }
    },
  },
};
</script>
<style scoped>
.udp-test {
  width: min(38rem, calc(100vw - 2rem));
  margin: auto;
}
.target {
  padding: 0.8rem 0;
}
.result {
  display: flex;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.55rem 0;
  border-bottom: 1px solid rgba(128, 128, 128, 0.2);
  overflow-wrap: anywhere;
}
.result > strong {
  flex-shrink: 0;
}
</style>
