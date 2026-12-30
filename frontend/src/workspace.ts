import { defineStore } from "pinia";
import { ref, shallowRef } from "vue";

export const modes = ["快速转换", "高清转换", "档案专业"] as const;
export type Mode = (typeof modes)[number];
export interface ConversionEngine {
  submit(files: readonly File[], mode: Mode): Promise<{ taskId: string }>;
  progress(
    taskId: string,
  ): Promise<{ total: number; completed: number; failed: number }>;
  cancel(taskId: string): Promise<void>;
}

// 通过适配器注入 Java 或 Go 实现。预览阶段不提交文件。
export const formats =
  ".pdf,.ofd,.doc,.docx,.xls,.xlsx,.ppt,.pptx,.jpg,.jpeg,.png,.tif,.tiff,.bmp";
export const keyOf = (f: File) =>
  JSON.stringify([f.webkitRelativePath || f.name, f.size, f.lastModified]);
export const useWorkspace = defineStore("workspace", () => {
  const files = shallowRef<File[]>([]);
  const mode = ref<Mode>("快速转换");
  const notice = ref("");
  function add(input: File[]) {
    const all = new Map(files.value.map((f) => [keyOf(f), f]));
    const before = all.size;
    for (const f of input) {
      if (
        f.size &&
        formats.split(",").some((ext) => f.name.toLowerCase().endsWith(ext))
      )
        all.set(keyOf(f), f);
    }
    files.value = Array.from(all.values());
    const skipped = input.length - all.size + before;
    notice.value = skipped
      ? "已跳过 " + skipped + " 个空文件、重复项或不支持的文件"
      : "";
  }
  function remove(file?: File) {
    files.value = files.value.filter((f) => file && f !== file);
    notice.value = "";
  }
  return { files, mode, notice, add, remove };
});
