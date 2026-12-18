<template>
  <section
    v-if="job || error"
    class="subscription-progress"
    :dir="$i18n.locale === 'fa' ? 'rtl' : undefined"
    aria-live="polite"
  >
    <p v-if="error" class="has-text-danger">{{ error }}</p>
    <template v-if="job">
      <div class="progress-summary">
        <button
          type="button"
          class="button is-small is-text"
          :aria-expanded="expanded"
          @click="expanded = !expanded"
        >
          <b-icon
            :icon="expanded ? 'chevron-up' : 'chevron-down'"
            size="is-small"
          />
          <strong
            >{{ $t("updates.title") }} · {{ state(job.state) }} ({{ done }}/{{
              job.sources.length
            }})</strong
          >
        </button>
        <span>{{ $t("updates.reloads", { count: job.reloadCount }) }}</span>
        <b-button
          v-if="job.canRetry"
          type="is-info"
          size="is-small"
          outlined
          :disabled="busy"
          @click="retry"
          >{{ $t("updates.retry") }}</b-button
        >
        <b-button
          v-if="active"
          type="is-danger"
          outlined
          size="is-small"
          :disabled="job.state === 'cancelling' || sending"
          @click="cancel"
          >{{ $t("operations.cancel") }}</b-button
        >
        <button
          v-else
          type="button"
          class="delete"
          :aria-label="$t('operations.close')"
          @click="dismiss"
        />
      </div>
      <p
        v-if="reviewSource"
        class="has-text-danger progress-warning"
        role="alert"
      >
        <strong
          >#{{ reviewSource.sourceID }}
          {{ label(reviewSource.sourceID) }}</strong
        >
        {{ $t("updates.reviewRequired") }}
      </p>
      <p v-if="job.probeMode === 'changed' && job.probe" class="progress-probe">
        {{ $t("updates.progress", job.probe) }}
        <span v-if="job.probe.reason" class="has-text-danger">{{
          reason(job.probe.reason)
        }}</span>
      </p>
      <div v-if="expanded" class="progress-sources">
        <b-select
          v-if="!active && recent.length > 1"
          size="is-small"
          :value="job.jobID"
          :aria-label="$t('updates.recent')"
          @input="switchJob"
        >
          <option v-for="item in recent" :key="item.jobID" :value="item.jobID">
            {{ new Date(item.startedAt * 1000).toLocaleString() }} ·
            {{ state(item.state) }}
          </option>
        </b-select>
        <div v-for="s in job.sources" :key="s.sourceID" class="progress-source">
          <strong>#{{ s.sourceID }} {{ label(s.sourceID) }}</strong>
          <span :class="{ 'has-text-danger': s.state === 'failed' }">{{
            state(s.state)
          }}</span>
          <span
            v-if="publicationKeys(s).length"
            class="publication-detail"
            :class="{ 'has-text-danger': needsReview(s) }"
            >{{ publicationKeys(s).map(state).join(" · ") }}</span
          >
          <span v-else-if="s.reason">{{ reason(s.reason) }}</span>
          <b-button
            v-if="
              !active &&
              s.state === 'failed' &&
              subscriptions.some((item) => item.sourceID === s.sourceID)
            "
            size="is-small"
            type="is-info"
            outlined
            :disabled="busy"
            @click="start([s.sourceID], job.probeMode)"
            >{{ $t("updates.retrySource") }}</b-button
          >
          <span v-if="s.state === 'succeeded'">{{
            $t("updates.delta", s)
          }}</span>
          <span v-if="s.probe && s.probe.planned">
            {{ $t("updates.progress", s.probe) }}
            {{ s.probe.reason ? reason(s.probe.reason) : "" }}
          </span>
          <span v-if="s.dnsChanged">{{ $t("updates.dnsChanged") }}</span>
          <span v-if="s.backendChanged">{{
            $t("updates.backendChanged", { count: s.backendChanged })
          }}</span>
        </div>
      </div>
    </template>
  </section>
</template>
<script>
import { nanoid } from "nanoid";
import {
  needsReview,
  publicationKeys,
} from "@/assets/js/subscriptionPublication.mjs";
const endpoint = () => apiRoot + "/subscriptionUpdates";
const inProgress = (job) =>
  job && ["queued", "updating", "probing", "cancelling"].includes(job.state);

export default {
  name: "SubscriptionUpdates",
  props: { subscriptions: { type: Array, required: true } },
  data: () => ({
    job: null,
    recent: [],
    error: "",
    expanded: false,
    sending: false,
    sequence: 0,
  }),
  computed: {
    reviewSource() {
      return this.job?.sources.find(needsReview);
    },
    active() {
      return !!inProgress(this.job);
    },
    done() {
      return this.job.sources.filter((s) => !inProgress(s)).length;
    },
    busy() {
      return this.sending || this.active;
    },
  },
  watch: {
    busy(value) {
      this.$emit("busy", value);
    },
  },
  mounted() {
    document.addEventListener("visibilitychange", this.visibility);
    this.reconnect();
  },
  beforeDestroy() {
    clearTimeout(this._timer);
    this.sequence++;
    document.removeEventListener("visibilitychange", this.visibility);
  },
  methods: {
    needsReview,
    publicationKeys,
    state(value) {
      return this.$t("updates." + value);
    },
    reason(value) {
      if (/^HTTP [1-5][0-9]{2}$/.test(value)) return value;
      return this.$te("updates." + value)
        ? this.state(value)
        : this.$t("updates.unknown");
    },
    label(id) {
      const source = this.subscriptions.find((s) => s.sourceID === id);
      if (!source) return this.$t("outbound.missingSource");
      return source.remarks && !source.remarks.includes("://")
        ? source.remarks
        : source.host;
    },
    dismiss() {
      this.job = null;
      this.error = "";
    },
    switchJob(id) {
      this.job = this.recent.find((item) => item.jobID === id) || this.job;
    },
    visibility() {
      clearTimeout(this._timer);
      if (!document.hidden && !this.sending && this.active) this.poll();
    },
    schedule() {
      clearTimeout(this._timer);
      if (this.active && !document.hidden)
        this._timer = setTimeout(this.poll, 2000);
    },
    receive(job) {
      // A source is committed as soon as it succeeds, even if later
      // downloads or the optional probes are still running.
      const previous = this.job?.jobID === job.jobID ? this.job.sources : [];
      const published = job.sources.some(
        (source, i) =>
          source.state === "succeeded" && previous[i]?.state !== "succeeded"
      );
      this.job = job;
      this.error = "";
      this.recent = [
        job,
        ...this.recent.filter((x) => x.jobID !== job.jobID),
      ].slice(0, 10);
      if (published || !this.active) this.$emit("refresh");
      this.schedule();
    },
    async reconnect() {
      const seq = ++this.sequence;
      try {
        const { data } = await this.$axios.get(endpoint());
        if (seq !== this.sequence || data.code !== "SUCCESS") return;
        this.recent = data.data.jobs;
        this.job = this.recent[0] || null;
        this.expanded = this.active;
        if (
          this.active &&
          this.job.sources.some((s) => s.state === "succeeded")
        )
          this.$emit("refresh");
        this.schedule();
      } catch {
        /* The node list can still be used on older backends. */
      }
    },
    async poll() {
      if (!this.active) return;
      const seq = ++this.sequence;
      try {
        const { data } = await this.$axios.get(
          endpoint() + "/" + this.job.jobID
        );
        if (seq !== this.sequence) return;
        if (data.code === "SUCCESS") this.receive(data.data);
        else {
          this.job = null;
          this.error = this.$t("updates.expired");
          this.$emit("refresh");
        }
      } catch {
        if (seq !== this.sequence) return;
        this.error = this.$t("updates.reconnecting");
        this.schedule();
      }
    },
    async start(ids, probeMode = "none") {
      if (this.busy || !ids.length) return;
      const signature = JSON.stringify([ids, probeMode]);
      if (this._submission?.signature !== signature)
        this._submission = { signature, requestKey: nanoid() };
      await this.send({
        method: "post",
        url: endpoint(),
        data: {
          subscriptionIDs: ids,
          probeMode,
          requestKey: this._submission.requestKey,
        },
      });
    },
    retry() {
      if (this.busy || !this.job?.canRetry) return;
      this.send({
        method: "post",
        url: endpoint() + "/" + this.job.jobID + "/retryProbe",
      });
    },
    cancel() {
      if (this.sending || !this.active) return;
      this.send({ method: "delete", url: endpoint() + "/" + this.job.jobID });
    },
    async send(config) {
      const seq = ++this.sequence;
      clearTimeout(this._timer);
      this.sending = true;
      try {
        const { data } = await this.$axios(config);
        if (seq !== this.sequence) return;
        if (data.code === "SUCCESS") {
          this._submission = null;
          this.expanded = true;
          this.receive(data.data);
          // On narrow screens the sticky toolbar can be several screens
          // below the progress panel. Reveal it once after an explicit start.
          if (config.method === "post") {
            this.$nextTick(() =>
              this.$el?.scrollIntoView?.({ block: "nearest" })
            );
          }
        } else {
          this.error = this.reason(data.message);
          this.schedule();
        }
      } catch {
        if (seq !== this.sequence) return;
        this.error = this.$t("updates.unknown");
        this.schedule();
      } finally {
        this.sending = false;
      }
    },
  },
};
</script>
<style scoped>
.subscription-progress {
  text-align: start;
  scroll-margin-top: 4.5rem;
  margin: 0.75rem 0;
  padding: 0.55rem 0.75rem;
  border: 1px solid rgba(128, 128, 128, 0.3);
  border-radius: 0.5rem;
  font-size: 0.85rem;
}
.progress-summary,
.progress-source {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.65rem;
}
.progress-summary > span {
  flex: 1;
}
.progress-source {
  padding: 0.5rem 0;
  border-top: 1px solid rgba(128, 128, 128, 0.2);
  overflow-wrap: anywhere;
}
.progress-warning {
  margin: 0.5rem 0;
  overflow-wrap: anywhere;
}
.publication-detail {
  flex: 1 1 15rem;
}
.progress-sources {
  margin-top: 0.5rem;
  max-height: 35vh;
  overflow: auto;
}
</style>
