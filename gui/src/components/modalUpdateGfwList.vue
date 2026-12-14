<template>
  <div
    class="modal-card"
    style="max-width: 480px; width: calc(100vw - 2rem); margin: auto"
  >
    <header class="modal-card-head">
      <p class="modal-card-title">
        {{ $t("gfwList.title") }}
      </p>
      <button
        type="button"
        class="delete"
        :aria-label="$t('operations.close')"
        @click="$emit('close')"
      ></button>
    </header>
    <section class="modal-card-body">
      <b-message type="is-info" class="after-line-dot5">
        <p>{{ $t("gfwList.messages.0") }}</p>
      </b-message>
      <b-message type="is-info" class="after-line-dot5">
        <p>{{ $t("gfwList.messages.1") }}</p>
      </b-message>
      <b-field :label="$t('gfwList.formName')">
        <b-input
          v-model="downloadLink"
          placeholder="https://example.com/LoyalsoldierSite.dat"
          custom-class="full-min-height horizon-scroll code-font"
        />
      </b-field>
      <b-message type="is-warning" class="after-line-dot5">
        <p>{{ $t("gfwList.messages.2") }}</p>
      </b-message>
    </section>
    <footer class="modal-card-foot flex-end">
      <button class="button" @click="$emit('close')">
        {{ $t("operations.cancel") }}
      </button>
      <button
        :disabled="disableDeleteBtn"
        class="button is-danger"
        @click="handleClickDelete"
      >
        {{ $t("operations.delete") }}
      </button>
      <button class="button is-primary" @click="handleClickSubmit">
        {{
          downloadLink == ""
            ? $t("operations.autoUpdate")
            : $t("operations.manualUpdate")
        }}
      </button>
    </footer>
  </div>
</template>
<script>
import { handleResponse } from "@/assets/js/utils";

export default {
  name: "ModalUpdateGfwList",
  data: () => ({
    disableDeleteBtn: false,
    downloadLink: "",
  }),
  created() {
    this.$axios({
      url: apiRoot + "/setting",
    }).then((res) => {
      handleResponse(res, this, () => {
        this.disableDeleteBtn = res.data.data.localGFWListVersion == "";
      });
    });
  },
  methods: {
    handleClickDelete() {
      this.$buefy.dialog.confirm({
        message: this.$t("gfwList.confirmRemoval"),
        confirmText: this.$t("operations.delete"),
        cancelText: this.$t("operations.cancel"),
        type: "is-danger",
        onConfirm: this.removeList,
      });
    },
    removeList() {
      this.$axios({
        url: apiRoot + "/gfwList",
        method: "delete",
      }).then((res) => {
        handleResponse(res, this, () => {
          this.$emit("close");
        });
      });
    },
    handleClickSubmit() {
      const downloadLink = this.downloadLink.trim();
      if (downloadLink && !/^https?:\/\//i.test(downloadLink)) {
        this.$buefy.toast.open({
          message: this.$t("gfwList.wrongCustomLink"),
          type: "is-warning",
          position: "is-top",
          duration: 5000,
          queue: false,
        });
        return;
      }
      let loading = this.$buefy.loading.open();
      this.$axios({
        url: apiRoot + "/gfwList",
        method: "put",
        timeout: 0,
        data: {
          downloadLink,
        },
      })
        .then((res) => {
          handleResponse(res, this, () => {
            this.$emit("close");
            this.$buefy.toast.open({
              message: this.$t("common.success"),
              type: "is-success",
              position: "is-top",
              duration: 3000,
              queue: false,
            });
          });
        })
        .finally(() => {
          loading.close();
        });
    },
  },
};
</script>
