<template>
  <div class="modal-card log-modal">
    <header class="modal-card-head">
      <p class="modal-card-title">
        {{ $tc("log.logModalTitle") }}
        <span class="log-count-pill">
          {{ $t("logTools.lines", { count: filteredItems.length }) }}
        </span>
      </p>
      <button
        type="button"
        class="delete"
        :aria-label="$t('operations.close')"
        @click="$parent.close()"
      ></button>
    </header>
    <section ref="section" :class="{ 'modal-card-body': true }">
      <div class="log-toolbar">
        <b-input
          v-model="searchQuery"
          size="is-small"
          icon="magnify"
          :icon-right="searchQuery ? 'close-circle' : ''"
          :icon-right-clickable="!!searchQuery"
          :placeholder="$t('logTools.searchPlaceholder')"
          class="log-search-input"
          @icon-right-click="searchQuery = ''"
        />
        <div class="log-toolbar-actions">
          <b-button
            size="is-small"
            icon-left="content-copy"
            :disabled="!filteredItems.length"
            @click="copyLogs"
          >
            {{ $t("logTools.copy") }}
          </b-button>
          <b-button
            size="is-small"
            icon-left="download-outline"
            :disabled="!filteredItems.length"
            @click="downloadLogs"
          >
            {{ $t("logTools.download") }}
          </b-button>
          <b-button
            size="is-small"
            icon-left="broom"
            :disabled="!items.length"
            @click="clearView"
          >
            {{ $t("logTools.clearView") }}
          </b-button>
        </div>
      </div>
      <div class="log-content" tabindex="0" @keydown="handleLogKeydown">
        <div v-if="!filteredItems.length" class="va-empty-state log-empty">
          {{ $t("logTools.empty") }}
        </div>
        <RecycleScroller
          v-else
          ref="logScroller"
          v-slot="{ item, index }"
          class="log-scroller"
          :items="filteredItems"
          :item-size="itemSize"
          :grid-items="1"
          :buffer="1000"
        >
          <div class="log-row" :style="{ height: `${itemSize}px` }">
            <span class="log-line-number">{{ index + 1 }}</span>
            <hightlight-log
              class="text"
              :style="{ lineHeight: `${itemSize}px` }"
              :text="item.text"
            ></hightlight-log>
          </div>
        </RecycleScroller>
      </div>
      <div class="log-footer">
        <div class="log-footer-left">
          <div class="log-footer-item">
            <div class="log-footer-label">{{ $tc("log.refreshInterval") }}</div>
            <div class="log-footer-control">
              <b-select v-model="intervalTime" @input="changeInterval">
                <option
                  v-for="candidate in intervalCandidate"
                  :key="candidate"
                  :value="candidate"
                >
                  {{ `${candidate} ${$tc("log.seconds")}` }}
                </option>
              </b-select>
            </div>
          </div>
          <div class="log-footer-item">
            <div class="log-footer-label">{{ $tc("log.category") }}</div>
            <div class="log-footer-control">
              <b-select v-model="levelFilter">
                <option
                  v-for="option in levelOptions"
                  :key="option.value"
                  :value="option.value"
                >
                  {{ $t(option.label) }}
                </option>
              </b-select>
            </div>
          </div>
          <div class="log-footer-item">
            <div class="log-footer-label">{{ $tc("log.source") }}</div>
            <div class="log-footer-control">
              <b-select v-model="sourceFilter">
                <option
                  v-for="option in sourceOptions"
                  :key="option.value"
                  :value="option.value"
                >
                  {{ option.value === "all" ? $t(option.label) : option.label }}
                </option>
              </b-select>
            </div>
          </div>
        </div>
        <div class="log-footer-right">
          <div class="log-footer-item">
            <div class="log-footer-label">{{ $tc("log.autoShowNew") }}</div>
            <div class="log-footer-control">
              <b-switch v-model="autoScoll" @input="changeScoll" />
            </div>
          </div>
        </div>
      </div>
    </section>
    <footer class="modal-card-foot flex-end">
      <b-button @click="$parent.close()">{{ $t("operations.close") }}</b-button>
    </footer>
  </div>
</template>

<script>
import HightlightLog from "@/components/highlightLog";
export default {
  components: { HightlightLog },
  data() {
    return {
      items: [],
      nextItemId: 0,
      endOfLine: true,
      fetching: false,
      currentSkip: 0,
      intervalId: 0,
      intervalTime: 5,
      intervalCandidate: [2, 5, 10, 15],
      itemSize: 28,
      autoScoll: true,
      searchQuery: "",
      levelFilter: "all",
      levelOptions: [
        { value: "all", label: "log.categories.all" },
        { value: "error", label: "log.categories.error" },
        { value: "warn", label: "log.categories.warn" },
        { value: "info", label: "log.categories.info" },
        { value: "debug", label: "log.categories.debug" },
        { value: "trace", label: "log.categories.trace" },
        { value: "other", label: "log.categories.other" },
      ],
      sourceFilter: "all",
      sourceOptions: [{ value: "all", label: "log.sources.all" }],
    };
  },
  computed: {
    filteredItems() {
      let filtered = this.items;

      if (this.levelFilter !== "all") {
        filtered = filtered.filter((item) => item.level === this.levelFilter);
      }

      if (this.sourceFilter !== "all") {
        filtered = filtered.filter((item) => item.source === this.sourceFilter);
      }

      const q = (this.searchQuery || "").trim().toLowerCase();
      if (q) {
        filtered = filtered.filter((item) =>
          (item.text || "").toLowerCase().includes(q)
        );
      }

      return filtered;
    },
  },
  created() {
    const rootSize =
      parseFloat(window.getComputedStyle(document.documentElement).fontSize) ||
      16;
    this.itemSize = Math.max(28, Math.round(rootSize * 1.75));
    this.autoScoll = !(localStorage.getItem("log.autoScoll") === "false");

    this.fetchLogs(false);
  },
  mounted() {
    this.intervalId = setInterval(() => {
      this.fetchLogs(true);
    }, this.intervalTime * 1000);
  },
  destroyed() {
    clearInterval(this.intervalId);
  },
  methods: {
    handleLogKeydown(event) {
      const scroller = this.$refs.logScroller;
      const el = scroller && scroller.$el ? scroller.$el : null;
      if (!el) {
        return;
      }
      const pageStep = Math.max(1, Math.floor(el.clientHeight * 0.9));
      switch (event.key) {
        case "Home":
          el.scrollTop = 0;
          event.preventDefault();
          break;
        case "End":
          el.scrollTop = el.scrollHeight;
          event.preventDefault();
          break;
        case "PageUp":
          el.scrollTop = Math.max(0, el.scrollTop - pageStep);
          event.preventDefault();
          break;
        case "PageDown":
          el.scrollTop = Math.min(el.scrollHeight, el.scrollTop + pageStep);
          event.preventDefault();
          break;
        default:
          break;
      }
    },
    detectLevel(text) {
      const lower = text.toLowerCase();
      if (lower.includes("[e]") || lower.includes(" error ")) {
        return "error";
      }
      if (lower.includes("[w]") || lower.includes(" warn")) {
        return "warn";
      }
      if (lower.includes("[d]") || lower.includes(" debug")) {
        return "debug";
      }
      if (lower.includes("[t]") || lower.includes(" trace")) {
        return "trace";
      }
      if (lower.includes("[i]") || lower.includes(" info")) {
        return "info";
      }
      return "other";
    },
    detectSource(text) {
      // TinyTun logs are prefixed with [tinytun] by the v2rayA log system.
      if (text.includes("[tinytun]")) {
        return "tinytun";
      }
      // 匹配 [xxx.go:123] 或 [xxxService] 格式
      const match = text.match(
        /\[([^\]]+\.go|[A-Za-z]+Service|[A-Za-z]+\.[A-Za-z]+)(?::\d+)?\]/
      );
      if (match) {
        return match[1];
      }
      return "other";
    },
    addSourceOption(source) {
      if (source && !this.sourceOptions.find((opt) => opt.value === source)) {
        this.sourceOptions.push({
          value: source,
          label: source,
        });
      }
    },
    fetchLogs(withSkip = true) {
      if (this.fetching) {
        return;
      }
      this.fetching = true;
      const config = {
        url: apiRoot + "/logger",
      };
      if (withSkip) {
        config.params = { skip: this.currentSkip };
      }
      this.$axios(config)
        .then((logs) => this.updateLog(logs))
        .catch(() => {})
        .finally(() => {
          this.fetching = false;
        });
    },
    updateLog(logs) {
      if (!logs || typeof logs.data !== "string" || logs.data.length === 0) {
        return;
      }
      const raw = logs.data;
      const endsWithNewline = raw.endsWith("\n");
      const trimmed = endsWithNewline ? raw.slice(0, -1) : raw;
      const lines = trimmed.split("\n");

      const makeItem = (text) => {
        const source = this.detectSource(text);
        this.addSourceOption(source);
        return {
          text,
          id: this.nextItemId++,
          level: this.detectLevel(text),
          source,
        };
      };

      if (this.endOfLine || this.items.length === 0) {
        const newItems = lines.map(makeItem);
        this.items = this.items.concat(newItems);
      } else {
        const last = this.items[this.items.length - 1];
        const mergedText = last.text + lines[0];
        const source = this.detectSource(mergedText);
        this.addSourceOption(source);
        last.text = mergedText;
        last.level = this.detectLevel(mergedText);
        last.source = source;
        if (lines.length > 1) {
          this.items = this.items.concat(lines.slice(1).map(makeItem));
        }
      }
      this.endOfLine = endsWithNewline;
      this.currentSkip += new Blob([raw]).size;
      if (this.autoScoll && this.filteredItems.length > 0) {
        this.$nextTick(() => {
          if (this.$refs.logScroller && this.filteredItems.length > 0) {
            this.$refs.logScroller.scrollToItem(this.filteredItems.length - 1);
          }
        });
      }
    },
    changeInterval(val) {
      this.intervalTime = val;
      clearInterval(this.intervalId);
      this.intervalId = setInterval(() => {
        this.fetchLogs(true);
      }, this.intervalTime * 1000);
    },
    changeScoll(val) {
      localStorage.setItem("log.autoScoll", val);
    },
    clearView() {
      this.items = [];
      this.endOfLine = true;
    },
    async copyLogs() {
      const content = this.filteredItems.map((i) => i.text).join("\n");
      if (!content) return;
      try {
        if (navigator.clipboard && navigator.clipboard.writeText) {
          await navigator.clipboard.writeText(content);
        } else {
          const ta = document.createElement("textarea");
          ta.value = content;
          ta.style.position = "fixed";
          ta.style.opacity = "0";
          document.body.appendChild(ta);
          ta.select();
          document.execCommand("copy");
          document.body.removeChild(ta);
        }
        this.$buefy.toast.open({
          message: this.$t("common.success"),
          type: "is-success",
          position: "is-top",
          duration: 2000,
          queue: false,
        });
      } catch (err) {
        this.$buefy.toast.open({
          message: err?.message || this.$t("common.fail"),
          type: "is-warning",
          position: "is-top",
          duration: 3000,
          queue: false,
        });
      }
    },
    downloadLogs() {
      const content = this.filteredItems.map((i) => i.text).join("\n");
      if (!content) return;
      const blob = new Blob([content], { type: "text/plain;charset=utf-8" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `v2raya-logs-${Date.now()}.log`;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
    },
  },
};
</script>

<style scoped>
.log-modal {
  width: 65rem;
  max-width: 95vw;
}

.log-count-pill {
  margin-left: 0.5rem;
  font-size: 0.78rem;
  font-weight: 500;
  color: var(--va-text-muted);
}

.log-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.65rem;
  margin-bottom: 0.75rem;
}

.log-search-input {
  flex: 1 1 240px;
  max-width: 380px;
}

.log-toolbar-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45rem;
}

.text {
  font-size: 0.84rem;
  line-height: 28px;
  white-space: nowrap;
}

.log-content {
  margin-bottom: 1.25rem;
  border: 1px solid var(--va-border);
  border-radius: var(--va-radius-sm);
  background: var(--va-surface-subtle);
  padding: 0.25rem 0.5rem;
}

.log-empty {
  height: 50vh;
  max-height: 460px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.log-row {
  display: flex;
  align-items: center;
  height: 28px;
  gap: 12px;
}

.log-line-number {
  min-width: 3.25rem;
  text-align: right;
  color: var(--va-text-subtle);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  user-select: none;
}

.log-footer {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1.5rem;
}

.log-footer-left {
  display: flex;
  align-items: flex-start;
  gap: 1.5rem;
  flex: 1;
  flex-wrap: wrap;
}

.log-footer-right {
  display: flex;
  align-items: flex-start;
  margin-left: auto;
}

.log-footer-item {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.5rem;
  min-width: 160px;
}

.log-footer-label {
  font-weight: 600;
  min-height: 1.5rem;
  font-size: 14px;
}

.log-footer-control ::v-deep .control,
.log-footer-control ::v-deep .select,
.log-footer-control ::v-deep select {
  width: 100%;
}

.log-footer-control ::v-deep .control {
  min-height: 40px;
  display: flex;
  align-items: center;
}

/* 移动端适配 */
@media screen and (max-width: 768px) {
  .log-modal {
    width: 100%;
    max-width: 100%;
    margin: 0;
  }

  .log-modal ::v-deep .modal-card-head {
    padding: 1rem;
  }

  .log-modal ::v-deep .modal-card-body {
    padding: 1rem;
  }

  .log-title {
    font-size: 14px;
    margin-bottom: 0.5rem;
  }

  .log-content {
    margin-bottom: 1rem;
  }

  .text {
    font-size: 12px;
    line-height: 22px;
  }

  .log-line-number {
    min-width: 2.5rem;
    font-size: 11px;
  }

  .log-row {
    gap: 8px;
  }

  .log-footer {
    flex-direction: column;
    gap: 1rem;
  }

  .log-footer-left {
    width: 100%;
    flex-direction: column;
    gap: 1rem;
  }

  .log-footer-right {
    width: 100%;
    margin-left: 0;
  }

  .log-footer-item {
    width: 100%;
    min-width: 100%;
    gap: 0.4rem;
  }

  .log-footer-label {
    font-size: 13px;
    min-height: auto;
  }

  .log-footer-control ::v-deep .control {
    min-height: 36px;
  }

  .log-footer-control ::v-deep select,
  .log-footer-control ::v-deep .select select {
    font-size: 14px;
  }
}

@media screen and (max-width: 480px) {
  .log-modal ::v-deep .modal-card-head {
    padding: 0.75rem;
  }

  .log-modal ::v-deep .modal-card-body {
    padding: 0.75rem;
  }

  .log-modal ::v-deep .modal-card-title {
    font-size: 16px;
  }

  .text {
    font-size: 11px;
    line-height: 20px;
  }

  .log-line-number {
    min-width: 2rem;
    font-size: 10px;
  }
}
</style>

<style lang="scss">
.log-scroller {
  height: 50vh;
  max-height: 600px;

  .vue-recycle-scroller__item-wrapper {
    overflow-x: auto;
  }
}

@media screen and (max-width: 768px) {
  .log-scroller {
    height: 40vh;
    max-height: 400px;
  }
}

@media screen and (max-width: 480px) {
  .log-scroller {
    height: 35vh;
    max-height: 300px;
  }
}

body.theme-dark {
  .log-modal {
    .log-title {
      color: var(--md-on-surface-variant);
    }

    .log-footer-label {
      color: var(--md-on-surface-variant);
    }

    .log-row .log-line-number {
      color: var(--va-text-subtle);
    }

    /* highlight.js github亮色主题覆盖 */
    .hljs {
      background: transparent !important;
      color: #c9d1d9 !important;
    }

    .hljs-number {
      color: #79c0ff !important;
    }

    .hljs-string {
      color: #a5d6ff !important;
    }

    .hljs-keyword,
    .hljs-selector-tag,
    .hljs-meta {
      color: #7ee787 !important;
    }

    .hljs-attr,
    .hljs-attribute {
      color: #ffa657 !important;
    }

    .hljs-comment,
    .hljs-quote {
      color: #8b949e !important;
    }

    .hljs-name,
    .hljs-tag {
      color: #7ee787 !important;
    }

    .hljs-title,
    .hljs-section {
      color: #d2a8ff !important;
    }

    .hljs-literal,
    .hljs-type,
    .hljs-built_in {
      color: #79c0ff !important;
    }

    .hljs-bullet,
    .hljs-symbol,
    .hljs-variable {
      color: #ffa657 !important;
    }

    .hljs-emphasis {
      color: #c9d1d9 !important;
      font-style: italic;
    }

    .hljs-strong {
      color: #c9d1d9 !important;
      font-weight: bold;
    }

    .hljs-link {
      color: #a5d6ff !important;
      text-decoration: underline;
    }

    .hljs-deletion {
      color: #ffa198 !important;
    }

    .hljs-addition {
      color: #7ee787 !important;
    }
  }
}
</style>
