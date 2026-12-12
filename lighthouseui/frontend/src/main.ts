import { createApp } from "vue";
import StartupError from "./components/StartupError.vue";
import App from "./App.vue";
import router from "./router";
import { useLighthouseStore } from "./stores/lighthouse";
import "vue-sonner/style.css";
import "./style.css";


(async () => {
  const store = useLighthouseStore();
  try {
    await store.bootstrap();
  } catch {
    createApp(StartupError).mount("#app");
    return;
  }
  if (store.state.authenticated) store.connectSocket();
  const app = createApp(App);
  app.use(router);
  await router.isReady();
  app.mount("#app");
})();
