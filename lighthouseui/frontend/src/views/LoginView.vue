<template>
  <div class="login-shell">
    <main class="login-panel">
      <div class="login-brand">
        <LighthouseMark class="login-brand-mark" />
        <span>GoForj Lighthouse</span>
      </div>

      <div class="login-heading">
        <h1 class="workspace-heading">Log in</h1>
        <p>Use the Lighthouse credentials for your Project.</p>
      </div>

      <form class="login-form" @submit.prevent="submit">
        <FormField label="Username">
          <Input
            v-model="username"
            aria-label="Username"
            autocomplete="username"
            placeholder="admin"
          />
        </FormField>

        <FormField label="Password">
          <div class="relative">
            <Input
              ref="passwordInput"
              v-model="password"
              aria-label="Password"
              :type="showPassword ? 'text' : 'password'"
              autocomplete="current-password"
              placeholder="LIGHTHOUSE_SECRET"
              class="pr-16"
            />
            <button
              type="button"
              class="absolute right-2 top-1/2 -translate-y-1/2 rounded-md border border-border/60 bg-muted/40 px-2 py-1 text-[10px] uppercase tracking-[0.2em] text-muted-foreground hover:text-foreground"
              @click="showPassword = !showPassword"
            >
              {{ showPassword ? "Hide" : "Show" }}
            </button>
          </div>
        </FormField>

        <p
          v-if="error"
          role="alert"
          class="rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive"
        >
          {{ error }}
        </p>

        <Button :disabled="submitting" type="submit" variant="default" class="mt-2 w-full">
          Log in
        </Button>
      </form>
    </main>
  </div>
</template>

<script setup lang="ts">
import { nextTick, onMounted, ref } from "vue";
import { lighthousePath } from "../lib/base-path";
import { useRouter } from "vue-router";
import { useLighthouseStore } from "../stores/lighthouse";
import Button from "../components/ui/button/Button.vue";
import FormField from "../components/ui/form/FormField.vue";
import Input from "../components/ui/input/Input.vue";
import LighthouseMark from "../components/LighthouseMark.vue";

const router = useRouter();
const store = useLighthouseStore();

const username = ref("admin");
const password = ref("");
const error = ref("");
const showPassword = ref(false);
const passwordInput = ref<{ focus: () => void } | null>(null);

const submitting = ref(false);
const submit = async () => {
  if (submitting.value) return;
  submitting.value = true;
  error.value = "";
  try {
    const res = await fetch(lighthousePath("/auth"), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ username: username.value, password: password.value }),
      signal: AbortSignal.timeout(10000),
    });
    if (!res.ok) {
      error.value = res.status === 401 ? "Invalid credentials." : "Login unavailable. Try again.";
      return;
    }
    await store.fetchAgents();
    await store.fetchLocal();
    if (!store.state.authenticated) throw new Error("No session");
    const next = router.currentRoute.value.query.next;
    const dest = typeof next === "string" && /^\/(?![\/\\])/.test(next) ? router.resolve(next) : null;
    await router.replace(dest?.matched.length && !dest.meta.public ? dest.fullPath : "/");
  } catch {
    error.value = "Unable to connect to Lighthouse. Try again.";
  } finally {
    submitting.value = false;
  }
};

onMounted(() => {
  nextTick(() => {
    passwordInput.value?.focus();
  });
});
</script>

<style scoped>
.login-shell {
  display: grid;
  min-height: 100dvh;
  width: 100%;
  place-items: center;
  padding: 1.5rem 1rem;
  background:
    linear-gradient(90deg, var(--divider) 1px, transparent 1px) center / 2.5rem 2.5rem,
    linear-gradient(var(--divider) 1px, transparent 1px) center / 2.5rem 2.5rem,
    radial-gradient(ellipse at 50% 10%, color-mix(in srgb, var(--primary) 8%, transparent), transparent 60%),
    var(--background);
}

.login-panel {
  width: min(100%, 26rem);
  padding: clamp(1.5rem, 5vw, 2rem);
  border: 1px solid var(--border);
  border-radius: 0.75rem;
  background: var(--card);
  box-shadow: var(--surface-shadow);
}

.login-brand {
  display: flex;
  align-items: center;
  gap: 0.625rem;
  margin-bottom: 1.75rem;
  color: var(--foreground);
  font-family: var(--font-display);
  font-weight: 600;
}

.login-brand-mark {
  width: 2rem;
  height: 2rem;
}

.login-heading p {
  margin-top: 0.5rem;
  color: var(--muted-foreground);
  font-size: 0.875rem;
}

.login-form {
  display: grid;
  gap: 1rem;
  margin-top: 1.5rem;
}
</style>
