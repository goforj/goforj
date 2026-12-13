import "htmx.org"
/* goforj:component-library:on:start */
import "basecoat-css/all"
/* goforj:component-library:end */
/* goforj:component-library:off:start
import "basecoat-css/basecoat"
import "basecoat-css/command"
import "basecoat-css/dropdown-menu"
import "basecoat-css/popover"
import "basecoat-css/sidebar"
goforj:component-library:end */
import "./style.css"
import "./shell.css"
// goforj:component-library:on:start
import { showcaseControllers } from "./components/showcase"
// goforj:component-library:end

type Controller = (root: HTMLElement) => void
type ThemePreference = "light" | "dark" | "system"
type BootOptions = { force?: boolean }
type BasecoatOptions = { force?: boolean }
type BasecoatRuntime = { initAll: (options?: BasecoatOptions) => void }
type BasecoatSidebar = HTMLElement & { toggle?: () => void }
type BasecoatToastConfig = {
  category: string
  title: string
  description: string
}
type BasecoatToaster = HTMLElement & { toast?: (config: BasecoatToastConfig) => HTMLElement }

declare global {
  interface Window {
    basecoat?: BasecoatRuntime
  }
}

const themeStorageKey = "theme"
const sidebarCollapsedStorageKey = "sidebar-collapsed"
const sidebarCollapsedClass = "sidebar-collapsed"

const controllers: Record<string, Controller> = {
  theme: themeController,
  // goforj:component-library:on:start
  ...showcaseControllers,
  // goforj:component-library:end
}

function systemPrefersDark() {
  return window.matchMedia("(prefers-color-scheme: dark)").matches
}

let sessionTheme: ThemePreference = "system"

function themePreference(): ThemePreference {
  let stored: string | null
  try {
    stored = localStorage.getItem(themeStorageKey)
  } catch {
    return sessionTheme
  }
  if (stored === "light" || stored === "dark" || stored === "system") {
    return stored
  }
  return sessionTheme
}

function resolveTheme(preference: ThemePreference) {
  if (preference === "system") {
    return systemPrefersDark()
  }
  return preference === "dark"
}

function applyTheme(preference: ThemePreference = themePreference()) {
  const dark = resolveTheme(preference)
  document.documentElement.classList.toggle("dark", dark)
  document.documentElement.style.colorScheme = dark ? "dark" : "light"
  document.querySelector<HTMLLinkElement>("[data-theme-icon]")?.setAttribute(
    "href",
    dark ? "/goforj-tile-dark.svg" : "/goforj-tile-light.svg",
  )
}

function setThemePreference(preference: ThemePreference) {
  sessionTheme = preference
  try {
    localStorage.setItem(themeStorageKey, preference)
  } catch {
    // The theme still applies when browser storage is blocked.
  }
  applyTheme(preference)
}

function storedSidebarCollapsed() {
  try {
    return localStorage.getItem(sidebarCollapsedStorageKey) === "true"
  } catch {
    return false
  }
}

function persistSidebarCollapsed(collapsed: boolean) {
  try {
    localStorage.setItem(sidebarCollapsedStorageKey, String(collapsed))
  } catch {}
}

function setSidebarCollapsed(collapsed: boolean, persist = true) {
  document.documentElement.classList.toggle(sidebarCollapsedClass, collapsed)
  document.querySelector<HTMLElement>(".gf-shell")?.classList.toggle(sidebarCollapsedClass, collapsed)
  if (persist) {
    persistSidebarCollapsed(collapsed)
  }
}

function boot(root: ParentNode = document, options: BootOptions = {}) {
  root.querySelectorAll<HTMLElement>("[data-gf-controller]").forEach((element) => {
    const name = element.dataset.gfController
    if (!name || (!options.force && element.dataset.gfControllerReady === "true")) {
      return
    }
    const controller = controllers[name]
    if (!controller) {
      return
    }
    element.dataset.gfControllerReady = "true"
    controller(element)
  })
}

function setupDocumentActions() {
  document.addEventListener("click", (event) => {
    const target = event.target
    if (!(target instanceof Element)) {
      return
    }

    // goforj:component-library:on:start
    const disclosure = target.closest<HTMLButtonElement>('[aria-controls="component-links"]')
    if (disclosure) {
      disclosure.setAttribute("aria-expanded", String(disclosure.getAttribute("aria-expanded") !== "true"))
      return
    }
    // goforj:component-library:end

    const toggle = target.closest<HTMLButtonElement>("[data-gf-password-toggle]")
    if (toggle) {
      const input = document.getElementById("login-password")
      if (input instanceof HTMLInputElement) {
        const reveal = input.type === "password"
        input.type = reveal ? "text" : "password"
        toggle.setAttribute("aria-label", reveal ? "Hide password" : "Show password")
      }
      return
    }

    const dialogBackdrop = target.closest<HTMLElement>("[data-gf-dialog-backdrop]")
    if (dialogBackdrop && target === dialogBackdrop) {
      event.preventDefault()
      closeClosestDialog(dialogBackdrop)
      return
    }

    if (target instanceof HTMLDialogElement && target.open) {
      event.preventDefault()
      target.close()
      return
    }

    const dialogTrigger = target.closest<HTMLElement>("[data-gf-open-dialog]")
    if (dialogTrigger) {
      event.preventDefault()
      openDialog(dialogTrigger.dataset.gfOpenDialog)
      return
    }

    const dialogClose = target.closest<HTMLElement>("[data-gf-close-dialog]")
    if (dialogClose) {
      event.preventDefault()
      if (dialogClose.dataset.gfToast) {
        dispatchToast(dialogClose)
      }
      closeClosestDialog(dialogClose)
      return
    }

    const toastTrigger = target.closest<HTMLElement>("[data-gf-toast]")
    if (toastTrigger) {
      event.preventDefault()
      dispatchToast(toastTrigger)
      return
    }

    const sidebarTrigger = target.closest<HTMLElement>("[data-gf-sidebar-toggle]")
    if (sidebarTrigger) {
      event.preventDefault()
      toggleSidebar()
      return
    }
  })

  document.addEventListener("keydown", (event) => {
    const commandShortcut = (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k"
    const sidebarShortcut = (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "b"
    if ((!commandShortcut && !sidebarShortcut) || !document.getElementById("app-sidebar")) {
      return
    }
    event.preventDefault()
    if (commandShortcut) {
      openDialog("gf-command-menu")
      return
    }
    toggleSidebar()
  })
}

function toggleSidebar() {
  if (!window.matchMedia("(min-width: 768px)").matches) {
    const sidebar = document.getElementById("app-sidebar") as BasecoatSidebar | null
    sidebar?.toggle?.()
    return
  }

  const shell = document.querySelector<HTMLElement>(".gf-shell")
  if (!shell) {
    return
  }
  const collapsed = !document.documentElement.classList.contains(sidebarCollapsedClass)
  setSidebarCollapsed(collapsed)
}

function restoreSidebar() {
  setSidebarCollapsed(storedSidebarCollapsed(), false)
}

function openDialog(id?: string) {
  if (!id) {
    return
  }
  const dialog = document.getElementById(id)
  if (!(dialog instanceof HTMLDialogElement)) {
    return
  }
  if (!dialog.open) {
    const search = dialog.querySelector<HTMLInputElement>(".command input")
    if (search?.value) {
      search.value = ""
      search.dispatchEvent(new Event("input", { bubbles: true }))
    }
    dialog.showModal()
  }
  const autofocus = dialog.querySelector<HTMLElement>("[data-gf-autofocus], input, button, a")
  autofocus?.focus()
}

function closeClosestDialog(element: Element) {
  const dialog = element.closest("dialog")
  if (dialog instanceof HTMLDialogElement) {
    dialog.close()
  }
}

function dispatchToast(trigger: HTMLElement) {
  const toaster = document.getElementById("toaster") as BasecoatToaster | null
  toaster?.toast?.({
    category: trigger.dataset.gfToast || "info",
    title: trigger.dataset.gfToastTitle || "Action complete",
    description: trigger.dataset.gfToastDescription || "",
  })
}

function themeController(root: HTMLElement) {
  const buttons = Array.from(root.querySelectorAll<HTMLButtonElement>("[data-gf-theme-option]"))
  const sync = () => {
    const preference = themePreference()
    buttons.forEach((button) => {
      const active = button.dataset.gfThemeOption === preference
      button.dataset.active = String(active)
      button.setAttribute("aria-pressed", String(active))
    })
  }

  buttons.forEach((button) => {
    button.addEventListener("click", () => {
      const preference = button.dataset.gfThemeOption
      if (preference === "light" || preference === "dark" || preference === "system") {
        setThemePreference(preference)
        sync()
      }
    })
  })
  sync()
}

applyTheme()
window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => {
  if (themePreference() === "system") {
    applyTheme("system")
  }
})

document.addEventListener("DOMContentLoaded", () => {
  setupDocumentActions()
  boot()
  restoreSidebar()
})
document.body.addEventListener("htmx:afterSwap", (event) => {
  if (event.target instanceof HTMLElement) {
    boot(event.target)
    if (event.target === document.body) restoreSidebar()
  }
})
document.body.addEventListener("htmx:historyRestore", () => {
  window.basecoat?.initAll({ force: true })
  boot(document, { force: true })
  restoreSidebar()
})
