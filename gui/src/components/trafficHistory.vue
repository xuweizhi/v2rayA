<template>
  <section class="history" :aria-label="$t('traffic.history')">
    <div v-if="history" class="history-settings">
      <span>{{ $t("traffic.recordHistory") }}</span>
      <b-button
        size="is-small"
        role="switch"
        :aria-checked="String(history.enabled)"
        :aria-label="$t('traffic.recordHistory')"
        :loading="saving"
        :disabled="saving"
        @click="toggleRecording"
      >
        {{ $t(history.enabled ? "traffic.recordOn" : "traffic.recordOff") }}
      </b-button>
    </div>
    <p v-if="error" role="alert" class="help is-danger">
      {{ error }}
      <button
        type="button"
        class="button is-text is-small"
        @click="fetchHistory"
      >
        {{ $t("traffic.retry") }}
      </button>
    </p>
    <p v-if="!history && !error" role="status">{{ $t("traffic.loading") }}</p>
    <template v-if="history">
      <p class="history-totals">
        <span
          >{{ $t("traffic.upload") }}
          <strong>{{ formatBytes(history.uploadBytes) }}</strong></span
        >
        <span
          >{{ $t("traffic.download") }}
          <strong>{{ formatBytes(history.downloadBytes) }}</strong></span
        >
      </p>
      <p v-if="!hasCoverage" class="va-empty-state">
        {{ $t(history.enabled ? "traffic.waitHistory" : "traffic.noHistory") }}
      </p>
      <template v-else>
        <div
          class="history-plot"
          :aria-label="$t('traffic.history')"
          role="group"
        >
          <button
            v-for="(bucket, index) in history.buckets"
            :key="bucket.hourStart"
            type="button"
            :class="[
              'hour',
              { selected: index === selected, observed: bucket.observedMs > 0 },
            ]"
            :aria-label="describe(bucket)"
            :title="describe(bucket)"
            :tabindex="index === selected ? 0 : -1"
            :aria-pressed="index === selected"
            @click="selected = index"
            @keydown.left.prevent="move(index - 1)"
            @keydown.right.prevent="move(index + 1)"
          >
            <template v-if="bucket.observedMs > 0">
              <span
                class="volume down"
                :style="{ height: height(bucket.downloadBytes) }"
              ></span>
              <span
                class="volume up"
                :style="{ height: height(bucket.uploadBytes) }"
              ></span>
            </template>
          </button>
        </div>
        <div class="history-axis">
          <span>{{ localHour(history.buckets[0].hourStart) }}</span>
          <span>{{
            localHour(history.buckets[history.buckets.length - 1].hourStart)
          }}</span>
        </div>
        <label class="history-selection">
          <select
            v-model.number="selected"
            class="hour-select"
            :aria-label="$t('traffic.hour')"
          >
            <option
              v-for="(bucket, index) in history.buckets"
              :key="bucket.hourStart"
              :value="index"
            >
              {{ localHour(bucket.hourStart) }}
            </option>
          </select>
          <span v-if="current && current.observedMs > 0">{{
            $t("traffic.coverage", {
              seconds: Math.round(current.observedMs / 1000),
            })
          }}</span>
          <span v-else>{{ $t("traffic.noSample") }}</span>
        </label>
        <p v-if="current && current.observedMs > 0" class="hour-detail">
          <span class="down-label"
            >{{ $t("traffic.download") }}
            {{ formatBytes(current.downloadBytes) }}</span
          >
          <span class="up-label"
            >{{ $t("traffic.upload") }}
            {{ formatBytes(current.uploadBytes) }}</span
          >
        </p>
      </template>
      <p class="help">{{ $t("traffic.historyNote") }}</p>
    </template>
  </section>
</template>

<script>
export default {
  name: "TrafficHistory",
  props: {
    range: { type: String, required: true },
    formatBytes: { type: Function, required: true },
  },
  data: () => ({
    history: null,
    selected: 0,
    request: 0,
    timer: null,
    saving: false,
    error: "",
  }),
  computed: {
    current() {
      return this.history?.buckets[this.selected];
    },
    hasCoverage() {
      return this.history?.buckets.some((hour) => hour.observedMs > 0);
    },
    peak() {
      return Math.max(
        1,
        ...this.history.buckets.map(
          (hour) => hour.downloadBytes + hour.uploadBytes
        )
      );
    },
  },
  watch: {
    range() {
      this.history = null;
      this.fetchHistory();
    },
  },
  created() {
    this.fetchHistory();
    this.timer = setInterval(() => {
      if (!this.saving) this.fetchHistory();
    }, 15000);
  },
  beforeDestroy() {
    clearInterval(this.timer);
    this.request++;
  },
  methods: {
    async fetchHistory() {
      const request = ++this.request;
      try {
        const { data } = await this.$axios.get(apiRoot + "/trafficHistory", {
          params: { range: this.range },
        });
        if (request !== this.request) return;
        if (data.code !== "SUCCESS") throw Error(data.message);
        const selectedHour = this.current?.hourStart;
        const latest = data.data;
        const existing = latest.buckets.findIndex(
          (hour) => hour.hourStart === selectedHour
        );
        const lastObserved = latest.buckets
          .map((hour) => hour.observedMs > 0)
          .lastIndexOf(true);
        this.selected =
          existing >= 0
            ? existing
            : lastObserved >= 0
            ? lastObserved
            : latest.buckets.length - 1;
        this.history = latest;
        this.error = "";
      } catch (err) {
        if (request === this.request)
          this.error = err.response?.data?.message || err.message;
      }
    },
    async toggleRecording() {
      if (this.saving) return;
      this.saving = true;
      this.request++;
      try {
        const { data } = await this.$axios.put(
          apiRoot + "/trafficHistory/settings",
          { enabled: !this.history.enabled }
        );
        if (data.code !== "SUCCESS") throw Error(data.message);
        if (this.history) this.history.enabled = data.data.enabled;
        await this.fetchHistory();
      } catch (err) {
        this.error = err.response?.data?.message || err.message;
      } finally {
        this.saving = false;
      }
    },
    localHour(epoch) {
      return new Date(epoch * 1000).toLocaleString(undefined, {
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      });
    },
    height(value) {
      return (value / this.peak) * 100 + "%";
    },
    describe(bucket) {
      const detail =
        bucket.observedMs > 0
          ? [
              this.$t("traffic.upload"),
              this.formatBytes(bucket.uploadBytes),
              this.$t("traffic.download"),
              this.formatBytes(bucket.downloadBytes),
            ].join(" ")
          : this.$t("traffic.noSample");
      return this.localHour(bucket.hourStart) + " · " + detail;
    },
    move(index) {
      this.selected = Math.max(
        0,
        Math.min(index, this.history.buckets.length - 1)
      );
      this.$nextTick(() => this.$el.querySelector(".hour.selected")?.focus());
    },
  },
};
</script>

<style scoped>
.history-settings,
.history-totals,
.history-selection,
.hour-detail,
.history-axis {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.75rem;
}
.history-settings {
  justify-content: space-between;
}
.history-totals {
  margin: 1rem 0;
}
.history-totals strong {
  font-size: 1.2rem;
}
.history-plot {
  height: 145px;
  display: flex;
  align-items: stretch;
  border-bottom: 1px solid var(--va-border);
}
.hour {
  flex: 1 1 0;
  min-width: 0;
  padding: 0;
  border: 0;
  background: transparent;
  display: flex;
  flex-direction: column-reverse;
  cursor: pointer;
}
.hour.observed {
  border-bottom: 2px solid #668b90;
}
.hour.selected,
.hour:hover {
  background: rgba(90, 135, 155, 0.15);
}
.volume {
  width: 100%;
}
.down {
  background: #3273dc;
}
.up {
  background: #00a582;
}
.history-axis {
  justify-content: space-between;
  color: var(--va-text-muted);
  font-size: 0.8rem;
}
.history-selection {
  margin: 0.9rem 0 0.3rem;
}
.hour-select {
  font: inherit;
  color: inherit;
  background: var(--va-surface);
  padding: 0.2rem;
  border: 1px solid var(--va-border);
  border-radius: 4px;
}
.up-label::before,
.down-label::before {
  content: "";
  display: inline-block;
  width: 0.6rem;
  height: 0.6rem;
  margin-right: 0.3rem;
  background: #00a582;
}
.down-label::before {
  background: #3273dc;
}
</style>
