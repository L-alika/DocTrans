import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";
import { readdirSync,readFileSync } from 'node:fs';
export default defineConfig({ base: "./", plugins: [vue(),{
 name:'offline-pdf-assets',
 generateBundle(){
  for(const dir of ['cmaps','standard_fonts']){
   const root='node_modules/pdfjs-dist/'+dir
   for(const name of readdirSync(root)){
    this.emitFile({type:'asset',fileName:dir+'/'+name,source:readFileSync(root+'/'+name)})
   }
  }
 }
}],build:{rollupOptions:{output:{assetFileNames:asset=>asset.name?.endsWith('.mjs')?'assets/[name]-[hash].js':'assets/[name]-[hash][extname]'}}}});
