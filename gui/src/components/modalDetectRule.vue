<template>
  <div
    class="modal-card"
    style="max-width: 640px; width: calc(100vw - 2rem); margin: auto"
  >
    <header class="modal-card-head">
      <p class="modal-card-title">{{ $t("operations.detectRule") }}</p>
      <button
        type="button"
        class="delete"
        :aria-label="$t('operations.close')"
        @click="$parent.close()"
      ></button>
    </header>
    <section class="modal-card-body">
      <b-field :label="$t('detectRule.domain')">
        <b-input
          v-model="detectRuleQuery.domain"
          placeholder="www.google.com"
          @keyup.enter.native="detect"
        />
      </b-field>
      <b-field :label="$t('detectRule.sourceIP')"
        ><b-input
          v-model.trim="detectRuleQuery.sourceIP"
          placeholder="192.0.2.8"
      /></b-field>
      <div class="columns">
        <div class="column">
          <b-field :label="$t('detectRule.port')">
            <b-input v-model="detectRuleQuery.port" placeholder="443" />
          </b-field>
        </div>
        <div class="column">
          <b-field :label="$t('detectRule.network')">
            <b-input v-model="detectRuleQuery.network" placeholder="tcp" />
          </b-field>
        </div>
        <div class="column">
          <b-field :label="$t('detectRule.inbound')">
            <b-input
              v-model.trim="detectRuleQuery.inbound"
              list="detect-inbound-tags"
              :placeholder="$t('detectRule.anyInbound')"
            />
            <datalist id="detect-inbound-tags">
              <option v-for="tag in inbounds" :key="tag" :value="tag"></option>
            </datalist>
          </b-field>
        </div>
      </div>
      <b-button
        type="is-primary"
        :loading="busy"
        :disabled="busy"
        @click="detect"
      >
        {{ $t("operations.confirm") }}
      </b-button>
      <p v-if="error" class="help is-danger" role="alert">{{ error }}</p>
      <div v-if="detectRuleResult" style="margin-top: 1rem">
        <p v-if="detectRuleResult.matched >= 0" class="detect-rule-hit">
          {{ $t("detectRule.hitOutbound") }}:
          <strong>{{ detectRuleResult.outbound || "-" }}</strong>
          （{{ $t("detectRule.ruleIndex") }}
          {{ detectRuleResult.matched + 1 }}）
        </p>
        <p v-else class="detect-rule-miss">
          {{ $t("detectRule.noMatch") }}
        </p>
        <p v-if="detectRuleResult.uncertain" class="help is-warning">
          {{ $t("detectRule.uncertain") }}
        </p>
        <p v-if="detectRuleResult.assetNote" class="detect-rule-note">
          {{ detectRuleResult.assetNote }}
        </p>
        <b-table
          :data="detectRuleResult.rules"
          :default-sort="['index', 'asc']"
          :per-page="100"
          striped
          hoverable
          style="max-height: 260px"
        >
          <b-table-column v-slot="p" field="index" label="#" numeric width="40">
            {{ p.row.index + 1 }}
          </b-table-column>
          <b-table-column v-slot="p" :label="$t('detectRule.rule')">
            <span
              :class="
                p.row.matched ? 'has-text-success' : 'has-text-grey-light'
              "
            >
              {{
                [
                  ...(p.row.domains || []),
                  ...(p.row.ips || []),
                  ...(p.row.source || []),
                  ...(p.row.inboundTag || []),
                  p.row.port,
                  p.row.network,
                ]
                  .filter(Boolean)
                  .join(" · ")
              }}
            </span>
            <small class="is-block">{{ p.row.reason }}</small>
          </b-table-column>
          <b-table-column
            v-slot="p"
            :label="$t('detectRule.outbound')"
            width="160"
          >
            <strong :class="p.row.matched ? 'has-text-success' : ''">
              {{ p.row.outbound || "-" }}
            </strong>
            <b-tag
              v-if="p.row.assetBased"
              size="is-small"
              type="is-warning"
              style="margin-left: 4px"
            >
              {{ $t("detectRule.assetBased") }}
            </b-tag>
          </b-table-column>
        </b-table>
      </div>
    </section>
    <footer class="modal-card-foot flex-end">
      <b-button @click="$parent.close()">
        {{ $t("operations.close") }}
      </b-button>
    </footer>
  </div>
</template>

<script>
export default {
  name: "ModalDetectRule",
  props: { connection: { type: Object, default: null } },
  data() {
    const {
      domain = "",
      sourceIP = "",
      port = "",
      network = "",
      inbound = "",
    } = this.connection || {};
    return {
      detectRuleQuery: { domain, sourceIP, port, network, inbound },
      detectRuleResult: null,
      inbounds: [],
      error: "",
      busy: false,
    };
  },
  async created() {
    try {
      const { data } = await this.$axios.get(apiRoot + "/routingRules");
      this.inbounds = data.data?.inbounds || [];
    } catch {
      /* Manual entry is also available when suggestions are unavailable. */
    }
  },
  methods: {
    async detect() {
      if (this.busy) return;
      this.busy = true;
      this.error = "";
      this.detectRuleResult = null;
      try {
        const { data } = await this.$axios.get(apiRoot + "/detectRule", {
          params: this.detectRuleQuery,
        });
        if (data.code !== "SUCCESS") throw Error(data.message);
        this.detectRuleResult = data.data.detectRule;
      } catch (err) {
        const message = err.response?.data?.message || err.message;
        this.error = /core is not running/i.test(message)
          ? this.$t("detectRule.startCore")
          : message;
      } finally {
        this.busy = false;
      }
    },
  },
};
</script>
