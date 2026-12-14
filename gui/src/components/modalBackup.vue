<template>
  <div
    class="modal-card"
    style="max-width: 660px; width: calc(100vw - 2rem); margin: auto"
  >
    <header class="modal-card-head">
      <p class="modal-card-title">{{ $t("backup.title") }}</p>
      <button
        type="button"
        class="delete"
        :aria-label="$t('operations.close')"
        @click="$parent.close()"
      ></button>
    </header>
    <section class="modal-card-body">
      <div class="backup-toolbar">
        <b-button
          type="is-primary"
          size="is-small"
          :loading="creating"
          @click="handleCreate"
        >
          {{ $t("backup.createNow") }}
        </b-button>
        <span class="backup-note">{{ $t("backup.note") }}</span>
      </div>
      <b-table :data="backups" :per-page="100" hoverable striped>
        <b-table-column v-slot="p" field="name" :label="$t('backup.name')">
          {{ p.row.name }}
        </b-table-column>
        <b-table-column
          v-slot="p"
          field="size"
          :label="$t('backup.size')"
          width="90"
        >
          {{ formatBytes(p.row.size) }}
        </b-table-column>
        <b-table-column
          v-slot="p"
          field="modTime"
          :label="$t('backup.time')"
          width="160"
        >
          {{ formatDate(p.row.modTime) }}
        </b-table-column>
        <b-table-column v-slot="p" :label="$t('operations.name')" width="190">
          <a
            class="button is-small is-success"
            :href="backupDownloadUrl(p.row.name, false)"
            target="_blank"
            rel="noopener noreferrer"
          >
            {{ $t("operations.export") }}
          </a>
          <b-button
            size="is-small"
            type="is-danger"
            outlined
            :disabled="restoring"
            @click="handleRestore('local', p.row.name)"
          >
            {{ $t("backup.restore") }}
          </b-button>
        </b-table-column>
      </b-table>

      <hr />
      <b-field :label="$t('backup.webdavUrl')" label-position="on-border">
        <b-input
          v-model="webdav.url"
          :disabled="remoteBusy"
          placeholder="https://dav.example.com/dav/v2raya"
        />
      </b-field>
      <div class="columns">
        <div class="column">
          <b-field
            :label="$t('backup.webdavUsername')"
            label-position="on-border"
          >
            <b-input v-model="webdav.username" :disabled="remoteBusy" />
          </b-field>
        </div>
        <div class="column">
          <b-field
            :label="$t('backup.webdavPassword')"
            label-position="on-border"
          >
            <b-input
              v-model="webdav.password"
              :disabled="remoteBusy"
              type="password"
              password-reveal
            />
          </b-field>
        </div>
      </div>
      <b-field
        :label="$t('backup.webdavConnectionMode')"
        label-position="on-border"
      >
        <b-select
          v-model="webdav.connectionMode"
          :disabled="remoteBusy"
          expanded
        >
          <option value="followSubscription">
            {{ $t("backup.connectionModes.followSubscription") }}
          </option>
          <option value="onlyDirect">
            {{ $t("backup.connectionModes.onlyDirect") }}
          </option>
          <option value="onlyProxy">
            {{ $t("backup.connectionModes.onlyProxy") }}
          </option>
          <option value="preferDirect">
            {{ $t("backup.connectionModes.preferDirect") }}
          </option>
          <option value="preferProxy">
            {{ $t("backup.connectionModes.preferProxy") }}
          </option>
        </b-select>
      </b-field>
      <div class="backup-toolbar">
        <b-button
          size="is-small"
          :loading="saving"
          :disabled="remoteBusy"
          @click="handleSaveWebdav"
        >
          {{ $t("backup.saveWebdav") }}
        </b-button>
        <b-button
          size="is-small"
          type="is-primary"
          :loading="uploading"
          :disabled="!webdav.url || remoteBusy"
          @click="handleUpload"
        >
          {{ $t("backup.uploadLatest") }}
        </b-button>
        <b-button
          size="is-small"
          :loading="listing"
          :disabled="!webdav.url || remoteBusy"
          @click="handleListRemote"
        >
          {{ $t("backup.refreshRemote") }}
        </b-button>
      </div>
      <b-table
        v-if="remoteItems.length || listed"
        :data="remoteItems"
        :per-page="100"
        hoverable
        striped
      >
        <b-table-column
          v-slot="p"
          field="name"
          :label="$t('backup.remoteFiles')"
        >
          {{ p.row.name }}
        </b-table-column>
        <b-table-column
          v-slot="p"
          field="size"
          :label="$t('backup.size')"
          width="90"
        >
          {{ formatBytes(p.row.size) }}
        </b-table-column>
        <b-table-column v-slot="p" :label="$t('operations.name')" width="190">
          <a
            class="button is-small is-success"
            :href="backupDownloadUrl(p.row.name, true)"
            target="_blank"
            rel="noopener noreferrer"
          >
            {{ $t("operations.export") }}
          </a>
          <b-button
            size="is-small"
            type="is-danger"
            outlined
            :disabled="remoteBusy"
            @click="handleRestore('webdav', p.row.name)"
          >
            {{ $t("backup.restore") }}
          </b-button>
        </b-table-column>
      </b-table>
    </section>
    <footer class="modal-card-foot flex-end">
      <b-button @click="$parent.close()">{{ $t("operations.close") }}</b-button>
    </footer>
  </div>
</template>

<script>
import { handleResponse } from "@/assets/js/utils";
export default {
  name: "ModalBackup",
  data: () => ({
    backups: [],
    remoteItems: [],
    listed: false,
    creating: false,
    saving: false,
    restoring: false,
    savedWebdav: null,
    uploading: false,
    listing: false,
    webdav: {
      url: "",
      username: "",
      password: "",
      connectionMode: "followSubscription",
    },
  }),
  computed: {
    remoteBusy() {
      return (
        !this.savedWebdav ||
        this.saving ||
        this.uploading ||
        this.listing ||
        this.restoring
      );
    },
  },
  created() {
    this.load();
    this.$axios({ url: apiRoot + "/setting", method: "get" })
      .then((res) => {
        if (res.data && res.data.code === "SUCCESS" && res.data.data) {
          const s = res.data.data.setting;
          this.webdav.url = s.webdavUrl || "";
          this.webdav.username = s.webdavUsername || "";
          this.webdav.password = s.webdavPassword || "";
          this.webdav.connectionMode =
            s.webdavConnectionMode || "followSubscription";
          this.savedWebdav = { ...this.webdav };
        } else {
          this.showWebdavError(
            new Error(res.data?.message || this.$t("common.dialogLoadError"))
          );
        }
      })
      .catch(this.showWebdavError);
  },
  methods: {
    backupDownloadUrl(name, remote) {
      const endpoint = remote ? "/webdavBackupDownload" : "/backupDownload";
      return (
        apiRoot +
        endpoint +
        "?filename=" +
        encodeURIComponent(name) +
        "&Authorization=" +
        encodeURIComponent(window.localStorage.getItem("token") || "")
      );
    },
    load() {
      this.$axios({ url: apiRoot + "/backups", method: "get" }).then((res) => {
        handleResponse(res, this, () => {
          this.backups = res.data.data.backups || [];
        });
      });
    },
    handleCreate() {
      if (this.creating) return;
      this.creating = true;
      this.$axios({ url: apiRoot + "/backup", method: "post" })
        .then((res) => {
          handleResponse(res, this, () => {
            this.$buefy.toast.open({
              message: this.$t("common.success"),
              type: "is-success",
              position: "is-top",
              duration: 3000,
              queue: false,
            });
            this.load();
          });
        })
        .finally(() => {
          this.creating = false;
        });
    },
    saveWebdavConfig() {
      const config = { ...this.webdav };
      if (
        Object.keys(config).every(
          (key) => config[key] === this.savedWebdav[key]
        )
      )
        return Promise.resolve();
      return this.$axios({
        url: apiRoot + "/setting",
        method: "patch",
        data: {
          webdavUrl: config.url,
          webdavUsername: config.username,
          webdavPassword: config.password,
          webdavConnectionMode: config.connectionMode,
        },
      }).then((res) => {
        if (!res.data || res.data.code !== "SUCCESS") {
          throw new Error(res.data?.message || this.$t("common.fail"));
        }
        this.remoteItems = [];
        this.listed = false;
        this.savedWebdav = config;
        return res;
      });
    },
    showWebdavError(err) {
      this.$buefy.toast.open({
        message:
          err?.response?.data?.message ||
          err?.message ||
          this.$t("common.fail"),
        type: "is-warning",
        position: "is-top",
        queue: false,
        duration: 5000,
      });
    },
    handleSaveWebdav() {
      if (this.remoteBusy) return;
      this.saving = true;
      this.saveWebdavConfig()
        .then(() => {
          this.$buefy.toast.open({
            message: this.$t("common.success"),
            type: "is-success",
            position: "is-top",
            duration: 3000,
            queue: false,
          });
        })
        .catch(this.showWebdavError)
        .finally(() => {
          this.saving = false;
        });
    },
    handleUpload() {
      if (this.remoteBusy) return;
      this.uploading = true;
      this.saveWebdavConfig()
        .then(() =>
          this.$axios({ url: apiRoot + "/webdavBackup", method: "post" })
        )
        .then((res) => {
          handleResponse(res, this, () => {
            this.$buefy.toast.open({
              message: this.$t("common.success"),
              type: "is-success",
              position: "is-top",
              duration: 3000,
              queue: false,
            });
          });
          if (res.data.code === "SUCCESS") return this.listRemote();
        })
        .catch((err) => this.showWebdavError(err))
        .finally(() => {
          this.uploading = false;
          this.load();
        });
    },
    handleListRemote() {
      if (this.remoteBusy) return;
      this.listing = true;
      this.saveWebdavConfig()
        .then(this.listRemote)
        .catch(this.showWebdavError)
        .finally(() => {
          this.listing = false;
        });
    },
    listRemote() {
      return this.$axios({
        url: apiRoot + "/webdavBackups",
        method: "get",
      }).then((res) => {
        handleResponse(res, this, () => {
          this.remoteItems = res.data.data.webdavBackups || [];
          this.listed = true;
        });
      });
    },
    handleRestore(source, name) {
      if (this.restoring) return;
      this.restoring = true;
      this.$buefy.dialog.confirm({
        title: this.$t("backup.restore"),
        message: this.$t("backup.restoreConfirm"),
        confirmText: this.$t("operations.confirm"),
        cancelText: this.$t("operations.cancel"),
        type: "is-danger",
        hasIcon: true,
        onCancel: () => {
          this.restoring = false;
        },
        onConfirm: () => {
          this.$axios({
            url: apiRoot + "/backupRestore",
            method: "post",
            data: { source, name },
          })
            .then((res) => {
              handleResponse(res, this, () => {
                this.$buefy.toast.open({
                  message: this.$t(
                    res.data.data?.restartRequired
                      ? "backup.restartRequired"
                      : "backup.restoring"
                  ),
                  type: "is-success",
                  position: "is-top",
                  duration: 3000,
                  queue: false,
                });
              });
            })
            .catch(this.showWebdavError)
            .finally(() => {
              this.restoring = false;
            });
        },
      });
    },
    formatBytes(bytes) {
      if (!bytes) return "0B";
      const units = ["B", "KB", "MB", "GB"];
      let i = 0;
      let v = bytes;
      while (v >= 1024 && i < units.length - 1) {
        v /= 1024;
        i++;
      }
      return v.toFixed(v >= 100 || i === 0 ? 0 : 1) + units[i];
    },
    formatDate(unixSec) {
      const d = new Date(unixSec * 1000);
      const pad = (n) => String(n).padStart(2, "0");
      return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(
        d.getDate()
      )} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
    },
  },
};
</script>

<style scoped>
.backup-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.55rem;
  margin-bottom: 0.75rem;
}

.backup-note {
  font-size: 0.82rem;
  color: var(--va-text-muted);
}
</style>
