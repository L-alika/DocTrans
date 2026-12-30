<script setup lang="ts">
import { ref, watchEffect } from "vue";
import { Moon, Sun, ArrowRightLeft, ShieldCheck } from "lucide-vue-next";
const dark = ref(localStorage.getItem("theme") === "dark");
watchEffect(() => {
  document.documentElement.dataset.theme = dark.value ? "dark" : "light";
  localStorage.setItem("theme", document.documentElement.dataset.theme);
});
</script>
<template>
  <header>
    <strong
      ><i><ArrowRightLeft /></i> 档通 <small>DocTrans</small></strong
    >
    <span>设计预览</span
    ><button
      class="icon"
      :aria-label="dark ? '浅色模式' : '深色模式'"
      @click="dark = !dark"
    >
      <Sun v-if="dark" /><Moon v-else />
    </button>
  </header>
  <RouterView />
  <footer>
    <ShieldCheck :size="16" /> 文件仅在本机读取 · 本次预览不会上传文件
  </footer>
</template>
