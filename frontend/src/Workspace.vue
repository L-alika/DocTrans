<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from "vue";
import { useRouter, useRoute } from "vue-router";
import {
  Zap,
  ScanText,
  Archive,
  FolderOpen,
  Plus,
  Check,
  ArrowLeft,
  ArrowRight,
  X,
  FileText,
} from "lucide-vue-next";
import { useWorkspace, formats, keyOf, modes } from "./workspace";
const w = useWorkspace(),
  router = useRouter(),
  route = useRoute();
const picker = ref<HTMLInputElement>(),
  folder = ref<HTMLInputElement>();
const dragging = ref(false);
const options = [
  {
    icon: Zap,
    title: "快速转换",
    desc: "直接生成 PDF",
    tag: "FAST",
    detail: "保留已有 PDF，跳过文字识别",
  },
  {
    icon: ScanText,
    title: "高清转换",
    desc: "识别扫描件文字",
    tag: "OCR",
    detail: "生成可搜索、可复制文字的双层 PDF",
  },
  {
    icon: Archive,
    title: "档案专业",
    desc: "按归档规则处理",
    tag: "ARCHIVE",
    detail: "默认生成 PDF，归档参数将在后续开放",
  },
];
const active = computed(() => options[modes.indexOf(w.mode)]);
const size = (bytes: number) =>
  bytes < 1048576
    ? Math.ceil(bytes / 1024) + " KB"
    : (bytes / 1048576).toFixed(1) + " MB";
const total = computed(() => size(w.files.reduce((n, f) => n + f.size, 0)));
function add(files?: FileList | null) {
  if (!files?.length) return;
  w.add([...files]);
  if (w.files.length) router.push("/files");
}
function change(e: Event) {
  const input = e.target as HTMLInputElement;
  add(input.files);
  input.value = "";
}
function paste(e: ClipboardEvent) {
  add(e.clipboardData?.files);
}
function remove(f: File) {
  w.remove(f);
  if (!w.files.length) router.replace("/");
}
onMounted(() => window.addEventListener("paste", paste));
onUnmounted(() => window.removeEventListener("paste", paste));
</script>
<template>
  <main
    @dragover.prevent="dragging = true"
    @dragleave.self="dragging = false"
    @drop.prevent="
      dragging = false;
      add($event.dataTransfer?.files);
    "
  >
    <input
      hidden
      type="file"
      multiple
      ref="picker"
      :accept="formats"
      @change="change"
    />
    <input
      hidden
      type="file"
      multiple
      ref="folder"
      webkitdirectory
      @change="change"
    />
    <section :class="{ dragging }">
      <div class="tab">
        文档转换
        <span
          >{{
            !w.files.length || route.path === "/"
              ? "01"
              : route.path === "/files"
                ? "02"
                : "03"
          }}
          / 03</span
        >
      </div>
      <div class="paper">
        <template v-if="route.path === '/' || !w.files.length">
          <h1>这次，怎么处理文件？</h1>
          <p>选择一种方式，或直接将文件拖到这里</p>
          <div class="covers">
            <button
              v-for="(o, i) in options"
              :key="o.tag"
              :aria-pressed="w.mode === modes[i]"
              @click="w.mode = modes[i]"
            >
              <small>DT / 0{{ i + 1 }}</small
              ><Check v-if="w.mode === modes[i]" class="check" :size="18" />
              <component
                :is="o.icon"
                class="art"
                :size="42"
                :stroke-width="1.45"
              />
              <b>{{ o.title }}</b>{{ o.desc }}
            </button>
          </div>
          <div class="actions">
            <button class="primary" @click="picker?.click()">
              <Plus />选择文件
            </button>
            <button @click="folder?.click()"><FolderOpen />选择文件夹</button>
            <button v-if="w.files.length" @click="router.push('/files')">
              已选 {{ w.files.length }} 项 <ArrowRight />
            </button>
          </div>
          <p class="hint">支持 PDF、OFD、Office 和图片 · Ctrl + V 粘贴文件</p>
        </template>
        <template v-else>
          <button
            class="back"
            @click="router.push(route.path === '/files' ? '/' : '/files')"
          >
            <ArrowLeft />返回上一步
          </button>
          <h1>{{ route.path === "/files" ? "整理文件" : "核对转换内容" }}</h1>
          <p>{{ w.mode }} · {{ w.files.length }} 个文件 · {{ total }}</p>
          <template v-if="route.path === '/files'">
            <div class="list">
              <div v-for="f in w.files" :key="keyOf(f)">
                <FileText /><span>{{ f.webkitRelativePath || f.name }}</span
                >{{ size(f.size)
                }}<button
                  class="icon"
                  :aria-label="'移除 ' + f.name"
                  @click="remove(f)"
                >
                  <X />
                </button>
              </div>
            </div>
            <div class="actions">
              <button @click="picker?.click()">继续添加</button
              ><button @click="router.push('/')">更改模式</button
              ><button class="primary" @click="router.push('/review')">
                核对输出 <ArrowRight />
              </button>
            </div>
          </template>
          <template v-else>
            <div class="review">
              <component :is="active.icon" :size="42" />
              <h2>{{ active.detail }}</h2>
              当前为交互预览，尚未连接转换引擎，不会生成文件。
            </div>
            <div class="actions">
              <button @click="router.push('/')">更改模式</button
              ><button class="primary" @click="router.push('/files')">
                返回清单
              </button>
            </div>
          </template>
        </template>
        <p role="status">{{ w.notice }}</p>
      </div>
    </section>
  </main>
</template>
