import { defineAsyncComponent, h, type Component } from "vue";
import RequestLoading from "../components/RequestLoading.vue";

// 工作区只有打开时才加载。等待较久和加载失败时都保留可读的反馈。
export function loadWorkspace<T extends Component>(name: string, loader: () => Promise<{ default: T }>): T {
  return defineAsyncComponent<T>({
    loader: async () => (await loader()).default,
    delay: 200,
    timeout: 30000,
    loadingComponent: {
      inheritAttrs: false,
      render: () => h(RequestLoading, { label: `正在加载${name}…`, style: { margin: "var(--chat-inset)" } }),
    },
    errorComponent: {
      inheritAttrs: false,
      render: () => h("p", { class: "agent-empty", role: "alert" }, `${name}加载失败，请刷新页面后重试。`),
    },
  });
}
