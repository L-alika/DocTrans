<script setup lang="ts">
import {ref,onMounted,onBeforeUnmount} from 'vue'
import type {PDFDocumentProxy,RenderTask} from 'pdfjs-dist'
const props=defineProps<{doc:PDFDocumentProxy;page:number;turn:number}>()
const canvas=ref<HTMLCanvasElement>(),failed=ref(false)
let task:RenderTask|undefined, disposed=false
onMounted(async()=>{
 try{
  const page=await props.doc.getPage(props.page)
  if(disposed||!canvas.value)return
  const size=page.getViewport({scale:1})
  const viewport=page.getViewport({scale:300/Math.max(size.width,size.height)})
  const el=canvas.value
  el.width=Math.ceil(viewport.width);el.height=Math.ceil(viewport.height)
  task=page.render({canvasContext:el.getContext('2d')!,viewport})
  await task.promise
  page.cleanup()
 }catch{if(!disposed)failed.value=true}
})
onBeforeUnmount(()=>{disposed=true;task?.cancel()})
</script>
<template>
<span v-if="failed">预览失败</span>
<canvas v-else ref="canvas" :style="{transform:'rotate('+turn+'deg)'}"/>
</template>
<style scoped>
canvas{max-height:132px;max-width:132px;box-shadow:0 1px 6px #0002;pointer-events:none}
</style>
