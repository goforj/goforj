import {
  Blocks,
  BookOpen,
  CheckCircle2,
  ChevronsUpDown,
  Command as CommandIcon,
  ChevronRight,
  Database,
  Eye,
  EyeOff,
  GitFork,
  KeyRound,
  Layers3,
  LayoutDashboard,
  LayoutTemplate,
  LogOut,
  Mail,
  Moon,
  Monitor,
  MousePointerClick,
  Palette,
  ShieldCheck,
  Sun,
  User,
  Workflow,
} from "lucide-react"
import type { LucideIcon } from "lucide-react"
import * as React from "react"
import { FormEvent, ReactNode, useEffect, useLayoutEffect, useMemo, useState } from "react"
import { Link, Navigate, Route, Routes, useLocation, useNavigate, useSearchParams } from "react-router-dom"
import logoLight from "./assets/goforj-tile-light.svg"
import logoDark from "./assets/goforj-tile-dark.svg"
import { Avatar, AvatarFallback } from "./components/ui/avatar"
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "./components/ui/breadcrumb"
import { ButtonGroup } from "./components/ui/button-group"
import { Button as UiButton } from "./components/ui/button"
import { Card as UiCard } from "./components/ui/card"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "./components/ui/collapsible"
import { Checkbox } from "./components/ui/checkbox"
import {
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandShortcut,
} from "./components/ui/command"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./components/ui/dropdown-menu"
import { Alert as UiAlert, AlertDescription as UiAlertDescription } from "./components/ui/alert"
import { Input } from "./components/ui/input"
import { Kbd } from "./components/ui/kbd"
import { Label } from "./components/ui/label"
import { Separator } from "./components/ui/separator"
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuAction,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
  SidebarProvider,
  SidebarRail,
  SidebarTrigger,
  useSidebar,
} from "./components/ui/sidebar"
import {
  authEnabled,
  AuthUser,
  changePassword,
  currentUser,
  login,
  logout,
  register,
  requestPasswordReset,
  resetPassword,
  updateProfile,
  verifyEmail,
} from "./lib/auth"
import { setThemePreference, themePreference, type ThemePreference } from "./lib/theme"
import { HeroCard, Field, Badge } from "./components/page"

// goforj:component-library:on:start
const Gallery = React.lazy(() => import("./components/showcase/Gallery"))
// goforj:component-library:end

type NavChild = {
  title: string
  path: string
}

type NavItem = {
  title: string
  path: string
  icon: LucideIcon
  children?: NavChild[]
}

const navItems: NavItem[] = [
  { title: "Dashboard", path: "/", icon: LayoutDashboard },
  // goforj:component-library:on:start
  {
    title: "Components",
    path: "/components",
    icon: Blocks,
    children: [
      { title: "Overview", path: "/components/overview" },
      { title: "Forms", path: "/components/forms" },
      { title: "Navigation", path: "/components/navigation" },
      { title: "Overlays", path: "/components/overlays" },
      { title: "Data", path: "/components/data" },
    ],
  },
  // goforj:component-library:end
]

const appName = import.meta.env.VITE_APP_NAME || "App"
const modifierKey = /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘" : "Ctrl"

const publicRoutes = new Map([
  ["/login", "Sign in"],
  ["/register", "Create account"],
  ["/forgot-password", "Forgot password"],
  ["/reset-password", "Reset password"],
  ["/verify-email", "Verify email"],
])

function routeTitle(pathname: string) {
  const publicTitle = publicRoutes.get(pathname)
  if (publicTitle) return publicTitle
  if (pathname.startsWith("/settings/profile")) return "Profile settings"
  if (pathname.startsWith("/settings/password")) return "Password settings"
  if (pathname.startsWith("/settings/appearance")) return "Appearance settings"
  for (const item of navItems) {
    const child = item.children?.find((candidate) => pathname.startsWith(candidate.path))
    if (child) return child.title
    if (pathname === item.path) return item.title
  }
  return "Dashboard"
}

export function App() {
  const [user, setUser] = useState<AuthUser | null>(null)
  const [loading, setLoading] = useState(authEnabled)
  const [commandOpen, setCommandOpen] = useState(false)
  const location = useLocation()
  const navigate = useNavigate()
  const isPublic = authEnabled && publicRoutes.has(location.pathname)
  const title = useMemo(() => routeTitle(location.pathname), [location.pathname])

  const parent = navItems.find((item) => item.children?.some((child) => child.path === location.pathname))

  useEffect(() => {
    document.title = `${title} · ${appName}`
  }, [title])

  useLayoutEffect(() => {
    window.scrollTo(0, 0)
  }, [location.pathname])

  useEffect(() => {
    if (!authEnabled) return
    let cancelled = false
    currentUser().then((loaded) => {
      if (!cancelled) {
        setUser(loaded)
        setLoading(false)
      }
    })
    return () => {
      cancelled = true
    }
  }, [])

  useEffect(() => {
    if (isPublic || (authEnabled && !user)) return
    function handleKeydown(event: KeyboardEvent) {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault()
        setCommandOpen((open) => !open)
      }
      if (event.key === "Escape") {
        setCommandOpen(false)
      }
    }
    window.addEventListener("keydown", handleKeydown)
    return () => window.removeEventListener("keydown", handleKeydown)
  }, [isPublic, user])

  async function handleLogout() {
    await logout()
    setUser(null)
    navigate("/login")
  }

  function selectUserMenu(path: string) {
    navigate(path)
  }

  if (loading) {
    return <div className="loading-screen">Loading GoForj...</div>
  }

  if (isPublic) {
    return (
      <Routes>
        <Route path="/login" element={<LoginView onLogin={setUser} />} />
        <Route path="/register" element={<RegisterView onRegister={setUser} />} />
        <Route path="/forgot-password" element={<ForgotPasswordView />} />
        <Route path="/reset-password" element={<ResetPasswordView />} />
        <Route path="/verify-email" element={<VerifyEmailView onVerified={setUser} />} />
      </Routes>
    )
  }

  if (authEnabled && !user) {
    return <Navigate to="/login" replace />
  }

  return (
    <SidebarProvider className="starter-shell" style={{ "--sidebar-width": "18rem" } as React.CSSProperties}>
      <AppSidebar
        user={user}
        pathname={location.pathname}
        onCommand={() => setCommandOpen(true)}
        onSelectUserMenu={selectUserMenu}
        onLogout={handleLogout}
      />

      <SidebarInset className="main">
        <header className="topbar">
          <SidebarTrigger className="topbar-trigger" />
          <Separator orientation="vertical" className="topbar-separator" />
          <Breadcrumb>
            <BreadcrumbList className="breadcrumb">
              {parent?.children?.[0] && (
                <>
                  <BreadcrumbItem className="hidden sm:inline-flex">
                    <Link to={parent.children[0].path}>{parent.title}</Link>
                  </BreadcrumbItem>
                  <BreadcrumbSeparator className="hidden sm:block" />
                </>
              )}
              <BreadcrumbItem>
                <BreadcrumbPage>{title}</BreadcrumbPage>
              </BreadcrumbItem>
            </BreadcrumbList>
          </Breadcrumb>
        </header>
        <div className="content">
          <Routes>
            <Route path="/" element={<DashboardView />} />
            {/* goforj:component-library:on:start */}
            <Route
              path="/components/*"
              element={
                <React.Suspense fallback={<p role="status">Loading components...</p>}>
                  <Gallery />
                </React.Suspense>
              }
            />
            {/* goforj:component-library:end */}
            {user && <>
              <Route path="/settings" element={<Navigate to="/settings/profile" replace />} />
              <Route path="/settings/profile" element={<SettingsProfileView user={user} onUser={setUser} />} />
              <Route path="/settings/password" element={<SettingsPasswordView />} />
              <Route path="/settings/appearance" element={<SettingsAppearanceView />} />
            </>}
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </div>
      </SidebarInset>
      <CommandMenu
        open={commandOpen}
        onClose={() => setCommandOpen(false)}
        onSelect={(path) => {
          navigate(path)
          setCommandOpen(false)
        }}
      />
    </SidebarProvider>
  )
}

function CommandMenu({ open, onClose, onSelect }: { open: boolean; onClose: () => void; onSelect: (path: string) => void }) {
  const commands = [
    { group: "Pages", title: "Dashboard", description: "Open the generated application overview.", path: "/", shortcut: "G D", icon: LayoutDashboard },
    // goforj:component-library:on:start
    { group: "Components", title: "Components overview", description: "Review the local React component reference.", path: "/components/overview", shortcut: "G C", icon: Blocks },
    { group: "Components", title: "Forms", description: "Inputs, validation, checkout, settings, and token entry examples.", path: "/components/forms", shortcut: "G F", icon: Workflow },
    { group: "Components", title: "Navigation", description: "Menus, command patterns, panes, tabs, and scroll surfaces.", path: "/components/navigation", shortcut: "G N", icon: LayoutTemplate },
    { group: "Components", title: "Overlays", description: "Dialogs, sheets, popovers, drawers, and row actions.", path: "/components/overlays", shortcut: "G O", icon: MousePointerClick },
    { group: "Components", title: "Data", description: "Tables, filters, metrics, pagination, dates, and reporting examples.", path: "/components/data", shortcut: "G T", icon: Database },
    // goforj:component-library:end
    ...(authEnabled ? [
      { group: "Settings", title: "Profile settings", description: "Edit the current generated auth profile.", path: "/settings/profile", shortcut: "S P", icon: User },
      { group: "Settings", title: "Password settings", description: "Change the account password.", path: "/settings/password", shortcut: "S W", icon: KeyRound },
      { group: "Settings", title: "Appearance settings", description: "Choose light, dark, or system theme.", path: "/settings/appearance", shortcut: "S A", icon: Palette },
    ] : []),
  ]
  const groups = Array.from(new Set(commands.map((command) => command.group)))

  return (
    <CommandDialog open={open} onOpenChange={(nextOpen) => { if (!nextOpen) onClose() }} title="Command Menu" description="Search for a page or action.">
      <CommandInput placeholder="Type a command or search..." />
      <CommandList>
        <CommandEmpty>No results found.</CommandEmpty>
        {groups.map((group) => (
          <CommandGroup key={group} heading={group}>
            {commands.filter((command) => command.group === group).map((command) => {
              const Icon = command.icon
              return (
                <CommandItem
                  key={command.path}
                  value={`${command.title} ${command.description}`}
                  onSelect={() => onSelect(command.path)}
                >
                  <Icon />
                  <span>{command.title}</span>
                  <CommandShortcut>{command.shortcut}</CommandShortcut>
                </CommandItem>
              )
            })}
          </CommandGroup>
        ))}
      </CommandList>
    </CommandDialog>
  )
}

function AppSidebar({
  user,
  pathname,
  onCommand,
  onSelectUserMenu,
  onLogout,
}: {
  user: AuthUser | null
  pathname: string
  onCommand: () => void
  onSelectUserMenu: (path: string) => void
  onLogout: () => void
}) {
  const { isMobile, setOpenMobile, state } = useSidebar()

  function openSettings(path: string) {
    closeMobile()
    onSelectUserMenu(path)
  }

  function closeMobile() {
    setOpenMobile(false)
  }

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader>
        <Link className="team-switcher" aria-label={appName} to="/" onClick={closeMobile}>
          <span className="team-switcher-mark">
            <ThemeLogo />
          </span>
          <span className="team-switcher-label">{appName}</span>
        </Link>
      </SidebarHeader>
      <SidebarContent className="gap-0">
        <SidebarGroup className="pt-0">
          <SidebarGroupLabel>Platform</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              {navItems.map((item) => (
                <NavSection key={item.path} item={item} pathname={pathname} onNavigate={closeMobile} collapsed={!isMobile && state === "collapsed"} />
              ))}
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
        <SidebarGroup>
          <SidebarGroupLabel>Resources</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton asChild tooltip="Repository">
                  <a href="https://github.com/goforj/goforj" target="_blank" rel="noreferrer" aria-label="Repository" onClick={closeMobile}>
                    <GitFork />
                    <span>Repository</span>
                  </a>
                </SidebarMenuButton>
              </SidebarMenuItem>
              <SidebarMenuItem>
                <SidebarMenuButton asChild tooltip="Documentation">
                  <a href="https://goforj.dev" target="_blank" rel="noreferrer" aria-label="Documentation" onClick={closeMobile}>
                    <BookOpen />
                    <span>Documentation</span>
                  </a>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
        <SidebarGroup className="mt-auto">
          <SidebarGroupLabel>Shortcuts</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton tooltip="Command Menu" onClick={() => { closeMobile(); onCommand() }}>
                  <CommandIcon />
                  <span>Command Menu</span>
                  {!isMobile && <Kbd className="ml-auto rounded-full border bg-background px-2">{modifierKey} K</Kbd>}
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>
      {user && <SidebarFooter>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton size="lg" className="account-trigger">
              <Avatar>
                <AvatarFallback>{initials(user)}</AvatarFallback>
              </Avatar>
              <span className="user-copy">
                <span>{displayName(user)}</span>
                <span>{user.email}</span>
              </span>
              <ChevronsUpDown className="ml-auto" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent
            side={isMobile ? "bottom" : "right"}
            align="end"
            sideOffset={4}
            className="w-56"
          >
            <DropdownMenuLabel className="p-0 font-normal">
              <div className="flex items-center gap-2 px-2 py-1.5 text-left text-sm">
                <Avatar>
                  <AvatarFallback>{initials(user)}</AvatarFallback>
                </Avatar>
                <div className="grid min-w-0 flex-1 gap-0.5 text-left">
                  <span className="truncate text-sm leading-none font-medium">{displayName(user)}</span>
                  <span className="truncate text-xs leading-none text-muted-foreground">{user.email}</span>
                </div>
              </div>
            </DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => openSettings("/settings/profile")}><User /> Profile</DropdownMenuItem>
            <DropdownMenuItem onClick={() => openSettings("/settings/appearance")}><Palette /> Appearance</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={onLogout}><LogOut /> Log out</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarFooter>}
      <SidebarRail />
    </Sidebar>
  )
}

function NavSection({ item, pathname, onNavigate, collapsed }: { item: NavItem; pathname: string; onNavigate?: () => void; collapsed: boolean }) {
  const Icon = item.icon
  const active = item.path === "/" ? pathname === "/" : pathname.startsWith(item.path)
  return (
    <SidebarMenuItem>
      {item.children && collapsed ? (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton asChild isActive={active} tooltip={item.title}>
              <button type="button" title={item.title} aria-label={item.title}>
                <Icon />
                <span>{item.title}</span>
              </button>
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent side="right" align="start" className="w-52">
            <DropdownMenuLabel>{item.title}</DropdownMenuLabel>
            {item.children.map((child) => (
              <DropdownMenuItem key={child.path} asChild>
                <Link to={child.path} onClick={onNavigate}>{child.title}</Link>
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      ) : (
        <SidebarMenuButton asChild isActive={active} tooltip={item.title}>
          <Link to={item.children?.[0]?.path ?? item.path} title={item.title} aria-label={item.title} onClick={onNavigate}>
            <Icon />
            <span>{item.title}</span>
          </Link>
        </SidebarMenuButton>
      )}
      {item.children && !collapsed && (
        <Collapsible key={pathname} defaultOpen={active}>
          <CollapsibleTrigger asChild>
            <SidebarMenuAction aria-label={`Toggle ${item.title}`} className="data-[state=open]:rotate-90">
              <ChevronRight />
            </SidebarMenuAction>
          </CollapsibleTrigger>
          <CollapsibleContent>
            <SidebarMenuSub>
              {item.children.map((child) => (
                <SidebarMenuSubItem key={child.path}>
                  <SidebarMenuSubButton asChild isActive={pathname === child.path}>
                    <Link to={child.path} onClick={onNavigate}>{child.title}</Link>
                  </SidebarMenuSubButton>
                </SidebarMenuSubItem>
              ))}
            </SidebarMenuSub>
          </CollapsibleContent>
        </Collapsible>
      )}
    </SidebarMenuItem>
  )
}

function PasswordToggle({ visible, onToggle }: { visible: boolean; onToggle: () => void }) {
  return (
    <UiButton type="button" variant="ghost" size="icon-sm" aria-pressed={visible} aria-label={visible ? "Hide password" : "Show password"} onClick={onToggle}>
      {visible ? <EyeOff /> : <Eye />}
    </UiButton>
  )
}

function LoginView({ onLogin }: { onLogin: (user: AuthUser) => void }) {
  const [identifier, setIdentifier] = useState("")
  const [password, setPassword] = useState("")
  const [remember, setRemember] = useState(false)
  const [showPassword, setShowPassword] = useState(false)
  const [error, setError] = useState("")
  const [submitting, setSubmitting] = useState(false)
  const navigate = useNavigate()

  async function submit(event: FormEvent) {
    event.preventDefault()
    setSubmitting(true)
    setError("")
    try {
      const user = await login(identifier, password, remember)
      onLogin(user)
      navigate("/")
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to sign in")
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <AuthShell>
      <form onSubmit={submit} className="auth-form">
        <AuthHeader title="Log in to your account" description="Enter your email and password below to log in" />
        <Alert message={error} />
        <Field label="Username or email">
          <input autoFocus value={identifier} onChange={(event) => setIdentifier(event.target.value)} autoComplete="username" placeholder="email@example.com" />
        </Field>
        <div className="field">
          <Label htmlFor="password">Password</Label>
          <div className="password-field">
            <Input id="password" value={password} onChange={(event) => setPassword(event.target.value)} type={showPassword ? "text" : "password"} autoComplete="current-password" placeholder="Password" />
            <PasswordToggle visible={showPassword} onToggle={() => setShowPassword(!showPassword)} />
          </div>
          <Link className="field-link" to="/forgot-password">Forgot password?</Link>
        </div>
        <Label className="check-row">
          <Checkbox className="dark:bg-transparent" checked={remember} onCheckedChange={(checked) => setRemember(Boolean(checked))} />
          <span>Remember me</span>
        </Label>
        <UiButton className="w-full" disabled={submitting}>
          {submitting ? "Logging in..." : "Log in"}
        </UiButton>
        <div className="auth-signup">
          Don't have an account? <Link to="/register">Sign up</Link>
        </div>
      </form>
    </AuthShell>
  )
}

function RegisterView({ onRegister }: { onRegister: (user: AuthUser) => void }) {
  const [displayName, setDisplayName] = useState("")
  const [email, setEmail] = useState("")
  const [password, setPassword] = useState("")
  const [confirm, setConfirm] = useState("")
  const [verificationLink, setVerificationLink] = useState("")
  const [error, setError] = useState("")
  const [showPassword, setShowPassword] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const navigate = useNavigate()

  async function submit(event: FormEvent) {
    event.preventDefault()
    setError("")
    if (password !== confirm) {
      setError("Passwords do not match.")
      return
    }
    setSubmitting(true)
    try {
      const result = await register(displayName, email, password, true)
      if (result.requires_email_verification) {
        setVerificationLink(`/verify-email?token=${encodeURIComponent(result.verification_token || "")}`)
        return
      }
      if (result.user) {
        onRegister(result.user)
      }
      navigate("/")
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to create your account.")
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <AuthShell>
      <form onSubmit={submit} className="auth-form">
        <AuthHeader title="Create your account" description="Enter your details below to sign up" />
        <Alert message={error} />
        {verificationLink ? (
          <div className="success-panel">
            <CheckCircle2 />
            <div>
              <strong>Account created</strong>
              <p>Open the verification route to finish this generated flow.</p>
              <Link to={verificationLink}>Verify email</Link>
            </div>
          </div>
        ) : null}
        <Field label="Name">
          <input value={displayName} onChange={(event) => setDisplayName(event.target.value)} autoComplete="name" placeholder="Full name" />
        </Field>
        <Field label="Email address">
          <input value={email} onChange={(event) => setEmail(event.target.value)} type="email" autoComplete="email" placeholder="email@example.com" />
        </Field>
        <div className="field">
          <Label htmlFor="password">Password</Label>
          <div className="password-field">
            <Input id="password" value={password} onChange={(event) => setPassword(event.target.value)} type={showPassword ? "text" : "password"} autoComplete="new-password" placeholder="Password" />
            <PasswordToggle visible={showPassword} onToggle={() => setShowPassword(!showPassword)} />
          </div>
          <p className="field-help">Password must include at least 8 characters, an uppercase letter, and a symbol.</p>
        </div>
        <Field label="Confirm password">
          <input value={confirm} onChange={(event) => setConfirm(event.target.value)} type={showPassword ? "text" : "password"} autoComplete="new-password" placeholder="Confirm password" />
        </Field>
        <UiButton className="w-full" disabled={submitting}>
          {submitting ? "Creating account..." : "Create account"}
        </UiButton>
        <div className="auth-signup">
          Already have an account? <Link to="/login">Log in</Link>
        </div>
      </form>
    </AuthShell>
  )
}

function ForgotPasswordView() {
  const [identifier, setIdentifier] = useState("")
  const [resetLink, setResetLink] = useState("")
  const [error, setError] = useState("")
  const [submitting, setSubmitting] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setError("")
    setSubmitting(true)
    try {
      const result = await requestPasswordReset(identifier)
      setResetLink(result.reset_token ? `/reset-password?token=${encodeURIComponent(result.reset_token)}` : "")
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to send reset instructions.")
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <AuthShell>
      <form onSubmit={submit} className="auth-form">
        <AuthHeader title="Forgot password" description="Enter your email to receive a password reset link" />
        <Alert message={error} />
        {resetLink ? (
          <div className="success-panel">
            <Mail />
            <div>
              <strong>Reset request ready</strong>
              <p>Use the reset route returned by the local API.</p>
              <Link to={resetLink}>Continue reset</Link>
            </div>
          </div>
        ) : null}
        <Field label="Email address">
          <input autoFocus value={identifier} onChange={(event) => setIdentifier(event.target.value)} type="email" autoComplete="off" placeholder="email@example.com" />
        </Field>
        <UiButton className="w-full" disabled={submitting}>
          {submitting ? "Sending reset link..." : "Email password reset link"}
        </UiButton>
        <div className="auth-signup">
          Or, return to <Link to="/login">log in</Link>
        </div>
      </form>
    </AuthShell>
  )
}

function ResetPasswordView() {
  const [params] = useSearchParams()
  const [password, setPassword] = useState("")
  const [confirm, setConfirm] = useState("")
  const [success, setSuccess] = useState(false)
  const [error, setError] = useState("")
  const [showPassword, setShowPassword] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const token = params.get("token") || ""

  async function submit(event: FormEvent) {
    event.preventDefault()
    setError("")
    if (password !== confirm) {
      setError("Passwords do not match.")
      return
    }
    setSubmitting(true)
    try {
      await resetPassword(token, password)
      setSuccess(true)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to reset your password.")
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <AuthShell>
      <form onSubmit={submit} className="auth-form">
        <AuthHeader title="Reset password" description="Please enter your new password below" />
        <Alert message={error} />
        {success ? (
          <div className="success-panel">
            <CheckCircle2 />
            <div>
              <strong>Password updated</strong>
              <p>You can now sign in with the new password.</p>
              <Link to="/login">Log in</Link>
            </div>
          </div>
        ) : null}
        <div className="field">
          <Label htmlFor="password">New password</Label>
          <div className="password-field">
            <Input id="password" value={password} onChange={(event) => setPassword(event.target.value)} type={showPassword ? "text" : "password"} autoComplete="new-password" placeholder="New password" />
            <PasswordToggle visible={showPassword} onToggle={() => setShowPassword(!showPassword)} />
          </div>
          <p className="field-help">Password must include at least 8 characters, an uppercase letter, and a symbol.</p>
        </div>
        <Field label="Confirm new password">
          <input value={confirm} onChange={(event) => setConfirm(event.target.value)} type={showPassword ? "text" : "password"} autoComplete="new-password" placeholder="Confirm new password" />
        </Field>
        <UiButton className="w-full" disabled={submitting || success}>
          {submitting ? "Resetting password..." : success ? "Password updated" : "Reset password"}
        </UiButton>
        <div className="auth-signup">
          Remembered it? <Link to="/login">Log in</Link>
        </div>
      </form>
    </AuthShell>
  )
}

function VerifyEmailView({ onVerified }: { onVerified: (user: AuthUser) => void }) {
  const [params] = useSearchParams()
  const [message, setMessage] = useState("")
  const [error, setError] = useState("")
  const [success, setSuccess] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const token = params.get("token") || ""

  async function submit() {
    if (!token) {
      setError("Verification link is invalid or incomplete.")
      return
    }
    setSubmitting(true)
    setError("")
    try {
      const user = await verifyEmail(token)
      onVerified(user)
      setSuccess(true)
      setMessage("Your email has been verified. Redirecting you to log in...")
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to verify your email.")
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <AuthShell>
      <section className="auth-form">
        <AuthHeader title="Verify email" description="Confirm your email address to continue" />
        {message ? <p className="status-message success">{message}</p> : null}
        <Alert message={error} />
        <UiButton className="w-full" type="button" disabled={submitting || success} onClick={submit}>
          {submitting ? "Verifying email..." : success ? "Email verified" : "Verify email"}
        </UiButton>
        <div className="auth-signup">
          Back to <Link to="/login">log in</Link>
        </div>
      </section>
    </AuthShell>
  )
}

function DashboardView() {
  // goforj:component-library:on:start
  return (
    <section className="page-stack">
      <HeroCard
        badges={["React application shell", "Local shadcn/ui source"]}
        dashboard
        title="Start from an application shell that already feels production-ready."
        description="React, Vite, Tailwind, and shadcn/ui source files are rendered directly into your app so your team can inspect, adapt, or replace every layer."
      />
      <div className="grid gap-4 @3xl:grid-cols-3">
        <FeatureCard icon={Database} title="Backend-integrated" description="Generated routes and controllers give the frontend a server-owned foundation from the start." />
        <FeatureCard icon={ShieldCheck} title="Auth-ready" description="Sign-in, session bootstrap, password reset, and account surfaces can be connected without rebuilding the shell." />
        <FeatureCard icon={Layers3} title="Composable UI foundation" description="The copied shadcn/ui components are local source, so your team can evolve them as product code." />
      </div>
      <UiCard className="px-6">
        <div className="flex flex-col gap-2 @3xl:flex-row @3xl:items-center @3xl:justify-between">
          <div>
            <h2 className="mb-1.5 leading-none font-semibold">Suggested next steps</h2>
            <p className="text-sm text-muted-foreground">Replace the starter examples with the first workflow your product actually needs.</p>
          </div>
          <Badge variant="secondary">App-owned</Badge>
        </div>
        <div className="grid gap-3 @3xl:grid-cols-3">
          <div className="rounded-lg border p-4">
            <p className="font-medium">1. Define a domain route</p>
            <p className="mt-1 text-sm text-muted-foreground">Create the API surface your first real screen depends on under <code>/api/v1</code>.</p>
          </div>
          <div className="rounded-lg border p-4">
            <p className="font-medium">2. Connect authentication</p>
            <p className="mt-1 text-sm text-muted-foreground">Wire sign-in, session bootstrap, and logout to the generated cookie-backed auth endpoints.</p>
          </div>
          <div className="rounded-lg border p-4">
            <p className="font-medium">3. Tailor the interface</p>
            <p className="mt-1 text-sm text-muted-foreground">Replace the starter content with product-specific views and extend the local shadcn/ui library as needed.</p>
          </div>
        </div>
      </UiCard>
    </section>
  )
  // goforj:component-library:end
  // goforj:component-library:off:start
  return (
    <section className="dashboard-canvas" aria-label="Empty dashboard canvas">
      <div className="dashboard-canvas-grid">
        <div className="dashboard-placeholder" />
        <div className="dashboard-placeholder" />
        <div className="dashboard-placeholder" />
      </div>
      <div className="dashboard-placeholder dashboard-placeholder-large" />
    </section>
  )
  // goforj:component-library:end
}

function SettingsProfileView({ user, onUser }: { user: AuthUser; onUser: (user: AuthUser) => void }) {
  const [name, setName] = useState(displayName(user))
  const [email, setEmail] = useState(user.email)
  const [message, setMessage] = useState("")
  const [saving, setSaving] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setMessage("")
    setSaving(true)
    try {
      const updated = await updateProfile(name, email)
      onUser(updated)
      setMessage("Profile updated.")
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "Unable to update profile.")
    } finally {
      setSaving(false)
    }
  }

  return (
    <SettingsLayout>
      <form className="settings-form" onSubmit={submit}>
        <SettingsHeader title="Profile" description="Update your name and email address." />
        <Field label="Name"><input value={name} onChange={(event) => setName(event.target.value)} autoComplete="name" /></Field>
        <Field label="Email address"><input value={email} onChange={(event) => setEmail(event.target.value)} type="email" autoComplete="username" /></Field>
        <p className="muted-copy">{user.email_verified_at ? "Your email address is verified and active for account recovery, sign-in alerts, and product notifications." : "Your email address is active for sign-in and notifications. Request verification after changing it."}</p>
        <StatusMessage message={message} />
        <UiButton disabled={saving}>{saving ? "Saving..." : "Save"}</UiButton>
      </form>
    </SettingsLayout>
  )
}

function SettingsPasswordView() {
  const [current, setCurrent] = useState("")
  const [password, setPassword] = useState("")
  const [confirm, setConfirm] = useState("")
  const [message, setMessage] = useState("")
  const [saving, setSaving] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setMessage("")
    if (password !== confirm) {
      setMessage("Passwords do not match.")
      return
    }
    setSaving(true)
    try {
      await changePassword(current, password)
      setMessage("Password updated.")
      setCurrent("")
      setPassword("")
      setConfirm("")
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "Unable to update password.")
    } finally {
      setSaving(false)
    }
  }

  return (
    <SettingsLayout>
      <form className="settings-form" onSubmit={submit}>
        <SettingsHeader title="Password" description="Choose a new password for your account." />
        <Field label="Current password"><input value={current} onChange={(event) => setCurrent(event.target.value)} type="password" autoComplete="current-password" /></Field>
        <Field label="New password"><input value={password} onChange={(event) => setPassword(event.target.value)} type="password" autoComplete="new-password" /></Field>
        <Field label="Confirm password"><input value={confirm} onChange={(event) => setConfirm(event.target.value)} type="password" autoComplete="new-password" /></Field>
        <StatusMessage message={message} />
        <UiButton disabled={saving}>{saving ? "Saving..." : "Save password"}</UiButton>
      </form>
    </SettingsLayout>
  )
}

function SettingsAppearanceView() {
  const [theme, setTheme] = useState<ThemePreference>(() => themePreference())
  const options: { label: string; value: ThemePreference; icon: LucideIcon }[] = [
    { label: "Light", value: "light", icon: Sun },
    { label: "Dark", value: "dark", icon: Moon },
    { label: "System", value: "system", icon: Monitor },
  ]

  function selectTheme(value: ThemePreference) {
    setTheme(value)
    setThemePreference(value)
  }

  return (
    <SettingsLayout>
      <div className="settings-form">
        <SettingsHeader title="Appearance settings" description="Choose a theme or follow your device settings." />
        <ButtonGroup className="theme-toggle" aria-label="Theme">
          {options.map(({ value, label, icon: Icon }) => (
            <UiButton key={value} variant="outline" aria-pressed={theme === value} onClick={() => selectTheme(value)}>
              <Icon />
              {label}
            </UiButton>
          ))}
        </ButtonGroup>
      </div>
    </SettingsLayout>
  )
}

function SettingsLayout({ children }: { children: ReactNode }) {
  const location = useLocation()
  const settingsNavItems = [
    { title: "Profile", path: "/settings/profile" },
    { title: "Password", path: "/settings/password" },
    { title: "Appearance", path: "/settings/appearance" },
  ]

  return (
    <section className="settings-page">
      <div className="settings-page-header">
        <h1>Settings</h1>
        <p>Manage your profile and account settings</p>
      </div>
      <div className="settings-shell">
        <aside className="settings-nav" aria-label="Settings">
          {settingsNavItems.map((item) => (
            <Link key={item.path} className={location.pathname === item.path ? "active" : ""} to={item.path}>{item.title}</Link>
          ))}
        </aside>
        <section className="settings-content">{children}</section>
      </div>
    </section>
  )
}

function AuthShell({ children }: { children: ReactNode }) {
  return (
    <div className="auth-shell">
      <section className="auth-main">
        <div className="auth-panel">
          <Link to="/" className="auth-logo">
            <ThemeLogo />
            <span className="sr-only">{appName}</span>
          </Link>
          {children}
        </div>
      </section>
    </div>
  )
}

function AuthHeader({ title, description }: { title: string; description: string }) {
  return <div className="auth-header"><h1>{title}</h1><p>{description}</p></div>
}

function FeatureCard({ icon: Icon, title, description }: { icon: LucideIcon; title: string; description: string }) {
  return (
    <UiCard className="gap-1.5 px-6 transition-shadow hover:shadow-md">
      <div className="mb-2 flex size-10 items-center justify-center rounded-lg bg-primary/10 text-primary"><Icon className="size-5" /></div>
      <h2 className="leading-none font-semibold">{title}</h2>
      <p className="text-sm text-muted-foreground">{description}</p>
    </UiCard>
  )
}

function Alert({ message }: { message: string }) {
  return message ? <UiAlert variant="destructive"><UiAlertDescription>{message}</UiAlertDescription></UiAlert> : null
}

function StatusMessage({ message }: { message: string }) {
  return message ? <p className="status-message">{message}</p> : null
}

function SettingsHeader({ title, description }: { title: string; description: string }) {
  return <div className="settings-header"><h2>{title}</h2><p>{description}</p></div>
}

function initials(user: AuthUser) {
  const parts = displayName(user).trim().split(/\s+/).filter(Boolean)
  if (parts.length >= 2) {
    return `${parts[0][0]}${parts[1][0]}`.toUpperCase()
  }
  return displayName(user).slice(0, 2).toUpperCase()
}

function displayName(user: AuthUser) {
  return user.display_name || user.username || "User"
}

function ThemeLogo() {
  return (
    <span className="theme-logo">
      <img className="theme-logo-light" src={logoLight} alt="" />
      <img className="theme-logo-dark" src={logoDark} alt="" />
    </span>
  )
}
