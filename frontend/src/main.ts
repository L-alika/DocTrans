import { createApp } from "vue";
import Desktop from "./Desktop.vue";
import {desktop} from "./bridge";
import { createPinia } from "pinia";
import { createRouter, createWebHashHistory } from "vue-router";
import App from "./App.vue";
import Workspace from "./Workspace.vue";
import "./style.css";

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: "/", component: Workspace },
    { path: "/files", component: Workspace },
    { path: "/review", component: Workspace },
    { path: "/:any(.*)", redirect: "/" },
  ],
});
if (desktop) createApp(Desktop).mount("#app");
else createApp(App).use(createPinia()).use(router).mount("#app");
