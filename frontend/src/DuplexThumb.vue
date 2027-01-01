<script setup lang="ts">
import {ref,onMounted,onBeforeUnmount} from 'vue'
import type {PDFDocumentProxy,RenderTask} from 'pdfjs-dist'
const props=defineProps<{doc:PDFDocumentProxy; page:number}>()
const emit=defineEmits<{ready:[];failed:[]}>()
const canvas=ref<HTMLCanvasElement>(),problem=ref(false)
let task:RenderTask|undefined,dead=false
onMounted(async()=>{
 try{
  const page=await props.doc.getPage(props.page)
  if(dead||!canvas.value)return
  const size=page.getViewport({scale:1})
  const vp=page.getViewport({scale:260/Math.max(size.width,size.height)})
  const el=canvas.value,ctx=el.getContext('2d',{alpha:false})
  if(!ctx||!(vp.width>0&&vp.height>0))throw Error('invalid preview')
  el.width=Math.max(1,Math.ceil(vp.width));el.height=Math.max(1,Math.ceil(vp.height))
  task=page.render({canvasContext:ctx,viewport:vp,background:'#fff'})
  await task.promise
  if(!dead)emit('ready')
  page.cleanup()
 }catch{if(!dead){problem.value=true;emit('failed')}}
})
onBeforeUnmount(()=>{dead=true;task?.cancel();if(canvas.value){canvas.value.width=0;canvas.value.height=0}})
</script>
<template><span v-if="problem">预览失败</span><canvas v-else ref="canvas" aria-hidden="true"/></template>
<style scoped>canvas{width:auto;height:auto;max-width:100%;max-height:136px;object-fit:contain;box-shadow:0 1px 5px #0002}</style>
