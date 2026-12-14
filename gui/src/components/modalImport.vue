<template>
  <div class="modal-card import-card">
    <header class="modal-card-head">
      <p class="modal-card-title">{{ $t("operations.import") }}</p>
      <button
        type="button"
        class="delete"
        :disabled="busy"
        :aria-label="$t('operations.close')"
        @click="$emit('close')"
      ></button>
    </header>
    <section class="modal-card-body">
      <template v-if="!result">
        <b-field :label="reviewed ? $t('import.url') : $t('import.source')">
          <b-input
            ref="source"
            v-model="source"
            :type="reviewed ? 'text' : 'textarea'"
            rows="3"
            :disabled="busy"
            spellcheck="false"
            autocapitalize="off"
            @input="sourceEdited"
            @keydown.ctrl.enter.native.prevent="submit"
          />
        </b-field>
        <div v-if="!reviewed" class="field">
          <label
            class="button is-light file-pick"
            :class="{ 'is-loading': reading }"
          >
            <input
              type="file"
              :disabled="busy"
              accept=".txt,.yaml,.yml,.json,.conf,image/*"
              @change="selectFile"
            />
            <span>{{ $t("import.file") }}</span>
          </label>
          <p class="help">{{ fileName || $t("import.formats") }}</p>
        </div>
        <div v-if="!reviewed" class="field">
          <b-checkbox
            v-model="extractJSON"
            :disabled="busy"
            @input="resetPreview"
          >
            {{ $t("jsonImport.title") }}
          </b-checkbox>
          <p v-if="extractJSON" class="help">{{ $t("jsonImport.hint") }}</p>
        </div>
        <div v-if="preview" class="json-preview">
          <p>
            {{
              $t("jsonImport.summary", {
                total: preview.items.length,
                valid: validIndexes.length,
              })
            }}
          </p>
          <div v-if="validIndexes.length" class="buttons">
            <b-button
              size="is-small"
              :disabled="busy"
              @click="selectedIndexes = validIndexes.slice()"
              >{{ $t("jsonImport.all") }}</b-button
            >
            <b-button
              size="is-small"
              :disabled="busy"
              @click="selectedIndexes = []"
              >{{ $t("jsonImport.none") }}</b-button
            >
          </div>
          <div
            v-for="entry in visibleItems"
            :key="entry.index"
            class="json-row"
          >
            <b-checkbox
              v-model="selectedIndexes"
              :native-value="entry.index"
              :disabled="busy || !entry.importable"
            >
              #{{ entry.index }} · {{ entry.tag || "—" }}
              <small>{{ entry.source }} {{ entry.protocol }}</small>
            </b-checkbox>
            <p v-if="entry.reason" class="help has-text-grey">
              {{ $t("jsonImport." + entry.reason) }}
            </p>
            <p v-if="entry.warning" class="help has-text-danger">
              {{ $t("checks." + entry.warning.code) }}
            </p>
          </div>
          <b-pagination
            v-if="preview.items.length > 20"
            :current.sync="page"
            :total="preview.items.length"
            :per-page="20"
            size="is-small"
          />
        </div>
        <template v-if="reviewed">
          <b-field :label="$t('subscription.remarks')">
            <b-input v-model="remarks" :disabled="busy" />
          </b-field>
          <b-field
            :label="$t('subscription.nodeDNS')"
            :message="$t('subscription.nodeDNSHelp')"
          >
            <b-input
              v-model="dns"
              :disabled="busy"
              type="textarea"
              rows="2"
              spellcheck="false"
            />
          </b-field>
        </template>
        <details v-if="!fileName && !extractJSON" class="field">
          <summary>{{ $t("import.credentials") }}</summary>
          <b-field :label="$t('subscription.decryptPassword')">
            <b-input
              v-model="password"
              :disabled="busy"
              type="password"
              autocomplete="off"
              password-reveal
            />
          </b-field>
          <b-field :label="$t('subscription.ageCredential')">
            <AgeCredential v-model="agePassword" :disabled="busy" />
          </b-field>
        </details>
        <p v-if="error" role="alert" class="help is-danger">{{ error }}</p>
      </template>
      <div v-else role="status">
        <p>{{ $t("import.summary", result) }}</p>
        <ul v-if="result.warnings">
          <li
            v-for="(note, i) in result.warnings"
            :key="i"
            :class="{ 'has-text-danger': note.severity === 'warning' }"
          >
            <span v-if="note.index">#{{ note.index }} · </span>
            {{ $t((note.severity ? "checks." : "import.") + note.code, note) }}
          </li>
        </ul>
        <ul class="skip-reasons">
          <li v-for="(reason, i) in result.reasons" :key="i">{{ reason }}</li>
        </ul>
      </div>
    </section>
    <footer class="modal-card-foot flex-end">
      <b-button :disabled="busy" @click="$emit('close')">
        {{ result ? $t("import.close") : $t("operations.cancel") }}
      </b-button>
      <b-button
        v-if="!result"
        type="is-primary"
        :disabled="
          busy || !source.trim() || (preview && !selectedIndexes.length)
        "
        :loading="sending"
        @click="submit"
      >
        {{ submitLabel }}
      </b-button>
    </footer>
  </div>
</template>

<script>
import { nanoid } from "nanoid";
import { Decoder } from "@nuintun/qrcode";
import AgeCredential from "./AgeCredential.vue";

export default {
  name: "ModalImport",
  components: { AgeCredential },
  data: () => ({
    extractJSON: false,
    preview: null,
    page: 1,
    selectedIndexes: [],
    source: "",
    fileName: "",
    remarks: "",
    dns: "",
    password: "",
    agePassword: "",
    reviewed: false,
    hadLinkDNS: false,
    reading: false,
    sending: false,
    result: null,
    error: "",
  }),
  computed: {
    busy() {
      return this.reading || this.sending;
    },
    validIndexes() {
      return (this.preview?.items || [])
        .filter((item) => item.importable)
        .map((item) => item.index);
    },
    visibleItems() {
      return (this.preview?.items || []).slice(
        (this.page - 1) * 20,
        this.page * 20
      );
    },
    submitLabel() {
      if (this.preview)
        return this.$t("jsonImport.apply", { n: this.selectedIndexes.length });
      if (this.extractJSON) return this.$t("jsonImport.preview");
      return this.needsReview
        ? this.$t("import.review")
        : this.$t("operations.confirm");
    },
    needsReview() {
      if (this.extractJSON) return false;
      const text = this.source.trim();
      if (this.reviewed || this.fileName || /\s/.test(text)) return false;
      if (/^(karing|clash|sing-box):\/\//i.test(text)) return true;
      if (!/^https:\/\//i.test(text)) return false;
      try {
        return new URL(text).searchParams.has("outbound-dns");
      } catch {
        return false;
      }
    },
  },
  watch: {
    busy(value) {
      this.$emit("busy", value);
    },
  },
  mounted() {
    this.$refs.source.focus();
  },
  methods: {
    resetPreview() {
      this.preview = null;
      this.selectedIndexes = [];
      this.page = 1;
      this.error = "";
    },
    sourceEdited() {
      this.resetPreview();
      this.reviewed = false;
      this.hadLinkDNS = false;
      this.remarks = "";
      this.dns = "";
      this.fileName = "";
      this.error = "";
    },
    async selectFile(event) {
      const file = event.target.files[0];
      event.target.value = "";
      if (!file || this.busy) return;
      this.resetPreview();
      if (this.extractJSON && file.size > 2 * 1024 * 1024) {
        this.source = this.fileName = "";
        this.error = this.$t("jsonImport.json_limit");
        return;
      }
      this.reading = true;
      this.error = "";
      const isImage = file.type.startsWith("image/");
      try {
        if (isImage) {
          const url = URL.createObjectURL(file);
          try {
            this.source = (await new Decoder().scan(url)).data;
          } finally {
            URL.revokeObjectURL(url);
          }
          this.fileName = "";
        } else {
          this.source = await file.text();
          this.fileName = file.name;
          if (!this.source.trim()) this.error = this.$t("import.emptyFile");
        }
      } catch {
        this.source = "";
        this.fileName = "";
        this.error = this.$t(
          isImage ? "import.qrcodeError" : "import.fileError"
        );
      } finally {
        this.reading = false;
      }
    },
    jsonError(message) {
      if (message === "json_expired" || message === "json_selection")
        this.resetPreview();
      const key = "jsonImport." + message;
      this.error = this.$te(key)
        ? this.$t(key)
        : message || this.$t("common.fail");
    },
    async submit() {
      if (this.busy || this.result || !this.source.trim()) return;
      this.sending = true;
      this.error = "";
      try {
        const jsonSource = {
          url: this.source,
          content: true,
          format: "jsonOutbounds",
        };
        if (this.extractJSON && !this.preview) {
          if (new Blob([this.source]).size > 2 * 1024 * 1024)
            return this.jsonError("json_limit");
          const { data } = await this.$axios.post(
            apiRoot + "/importPreview",
            jsonSource
          );
          if (data.code !== "SUCCESS") return this.jsonError(data.message);
          this.preview = data.data;
          this.selectedIndexes = this.validIndexes.slice();
          return;
        }
        if (this.extractJSON && !this.selectedIndexes.length) return;
        if (this.needsReview) {
          const { data } = await this.$axios.post(apiRoot + "/importLink", {
            url: this.source.trim(),
          });
          if (data.code !== "SUCCESS") {
            this.error = data.message;
            return;
          }
          this.source = data.data.url;
          this.remarks = data.data.remarks || "";
          this.dns = (data.data.nodeDNS || []).join("\n");
          this.hadLinkDNS = Boolean(this.dns);
          this.fileName = "";
          this.reviewed = true;
          return;
        }
        if (this.reviewed && !/^https?:\/\//i.test(this.source.trim())) {
          this.error = this.$t("import.invalidSubscription");
          return;
        }
        const dns = this.dns
          .split(/[\n,]+/)
          .map((s) => s.trim())
          .filter(Boolean);
        const payload = this.extractJSON
          ? {
              ...jsonSource,
              selectedIndexes: this.selectedIndexes,
              revision: this.preview.revision,
            }
          : {
              url: this.source.trim(),
              content: Boolean(this.fileName),
              remarks: this.reviewed ? this.remarks : undefined,
              nodeDNS:
                this.reviewed && (this.hadLinkDNS || dns.length)
                  ? dns
                  : undefined,
              password: this.password || undefined,
              agePassword: this.agePassword || undefined,
            };
        // Reuse the operation ID only for a retry with an unknown outcome.
        // A changed payload or a new dialog is a distinct, intentional import.
        const key = JSON.stringify(payload);
        if (this.pendingImport?.key !== key)
          this.pendingImport = { key, id: nanoid() };
        const { data } = await this.$axios.post(apiRoot + "/import", payload, {
          requestId: this.pendingImport.id,
          timeout: 105000, // allow the server's 90 s deadline to respond first
        });
        this.pendingImport = null;
        if (data.code !== "SUCCESS") {
          if (this.extractJSON) return this.jsonError(data.message);
          this.error = data.message;
          return;
        }
        this.$emit("imported");
        const result = data.data.importResult;
        if (result && (result.skipped || result.warnings?.length)) {
          this.result = result;
        } else {
          this.$buefy.toast.open({
            message: result
              ? this.$t("import.summary", result)
              : this.$t("common.success"),
            type: "is-success",
          });
          this.$emit("close");
        }
      } catch (err) {
        this.error = err.message || this.$t("common.fail");
      } finally {
        this.sending = false;
        this.$emit("busy", false);
      }
    },
  },
};
</script>

<style scoped>
.import-card {
  width: min(32rem, 92vw);
  margin: auto;
}
.json-preview {
  margin-top: 0.75rem;
  overflow-wrap: anywhere;
}
.json-preview .buttons {
  margin: 0.5rem 0;
}
.json-row {
  padding: 0.5rem 0;
  border-top: 1px solid var(--va-border);
}
.json-row small {
  color: var(--va-text-muted);
  margin-left: 0.35rem;
}
.json-row .help {
  margin-left: 1.6rem;
}
.file-pick {
  position: relative;
  overflow: hidden;
}
.file-pick:focus-within {
  outline: 2px solid currentColor;
}
.file-pick input {
  position: absolute;
  inset: 0;
  width: 100%;
  opacity: 0;
  cursor: pointer;
}
summary {
  cursor: pointer;
  margin-bottom: 0.5rem;
}
.skip-reasons {
  list-style: disc;
  margin: 0.5rem 0 0 1.25rem;
  overflow-wrap: anywhere;
}
</style>
