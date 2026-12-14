<template>
  <div class="modal-card review-nodes">
    <header class="modal-card-head">
      <p class="modal-card-title">{{ $t("checks.title") }}</p>
      <button
        type="button"
        class="delete"
        :aria-label="$t('operations.close')"
        @click="$emit('close')"
      />
    </header>
    <section class="modal-card-body">
      <p>{{ $t("checks.scope") }}</p>
      <progress
        v-if="loading"
        class="progress is-small is-primary"
        :max="total || 1"
        :value="items.length"
      />
      <b-message v-if="error" type="is-warning" :closable="false">{{
        error
      }}</b-message>
      <template v-if="!loading && !error">
        <b-field :label="$t('checks.filter')">
          <b-select v-model="filter" expanded @input="page = 1">
            <option value="">
              {{ $t("checks.all") }} ({{ items.length }})
            </option>
            <option v-for="(count, code) in counts" :key="code" :value="code">
              {{ $t("checks." + code) }} ({{ count }})
            </option>
          </b-select>
        </b-field>
        <div v-for="item in current" :key="item.index" class="review-node">
          <div>
            <strong
              >#{{ item.which.id }} ·
              {{ item.node.name || item.node.net }}</strong
            >
            <p :class="{ 'has-text-danger': item.severity === 'warning' }">
              {{ $t("checks." + item.code) }}
            </p>
            <small v-if="item.field">{{ item.field }}</small>
          </div>
          <b-button
            v-if="!item.sourceID"
            size="is-small"
            @click="act(item, 'edit')"
          >
            {{ $t("operations.modify") }}
          </b-button>
          <b-button v-else size="is-small" @click="act(item, 'toggle')">
            {{
              $t(
                item.node.disabled
                  ? "operations.enableNode"
                  : "operations.disableNode"
              )
            }}
          </b-button>
        </div>
        <b-pagination
          v-if="filtered.length > 20"
          :current.sync="page"
          :total="filtered.length"
          :per-page="20"
          size="is-small"
        />
      </template>
    </section>
    <footer class="modal-card-foot flex-end">
      <b-button @click="$emit('close')">{{ $t("operations.close") }}</b-button>
    </footer>
  </div>
</template>
<script>
import { locateServer } from "@/assets/js/utils";
export default {
  name: "ModalNodeChecks",
  props: {
    view: { type: Object, required: true },
    sourceID: { type: Number, default: 0 },
    whiches: { type: Array, default: () => [] },
  },
  data: () => ({
    items: [],
    loading: true,
    error: "",
    filter: "",
    total: 0,
    page: 1,
  }),
  computed: {
    counts() {
      const counts = {};
      for (const item of this.items)
        counts[item.code] = (counts[item.code] || 0) + 1;
      return counts;
    },
    filtered() {
      return this.filter
        ? this.items.filter((item) => item.code === this.filter)
        : this.items;
    },
    current() {
      return this.filtered.slice((this.page - 1) * 20, this.page * 20);
    },
  },
  created() {
    this.load();
  },
  beforeDestroy() {
    this._disposed = true;
  },
  methods: {
    async load() {
      try {
        do {
          const { data } = await this.$axios.post(apiRoot + "/nodeChecks", {
            whiches: this.whiches,
            sourceID: this.sourceID,
            revision: this.view.revision,
            offset: this.items.length,
            limit: 250,
          });
          if (this._disposed) return;
          if (
            data.code !== "SUCCESS" ||
            data.data.revision !== this.view.revision
          ) {
            this.error = this.$t("checks.changed");
            this.$emit("refresh");
            return;
          }
          this.total = data.data.total;
          for (const item of data.data.items) {
            const node = locateServer(this.view, item.which);
            if (!node) throw new Error();
            this.items.push({ ...item, node });
          }
          if (!data.data.items.length) break;
        } while (this.items.length < this.total);
        this.items.sort(
          (a, b) =>
            Number(b.severity === "warning") - Number(a.severity === "warning")
        );
      } catch {
        this.error = this.$t("checks.failed");
      } finally {
        this.loading = false;
      }
    },
    act(item, action) {
      this.$emit("action", { action, item, revision: this.view.revision });
      this.$emit("close");
    },
  },
};
</script>
<style scoped>
.review-nodes {
  width: min(41rem, calc(100vw - 2rem));
  margin: auto;
}
.review-nodes .field {
  margin: 1rem 0;
}
.review-node {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  justify-content: space-between;
  padding: 0.7rem 0;
  border-top: 1px solid rgba(128, 128, 128, 0.2);
  overflow-wrap: anywhere;
}
.review-node p {
  font-size: 0.9rem;
}
</style>
