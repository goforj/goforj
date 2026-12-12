import {
  ArrowRight,
  BarChart3,
  Blocks,
  CalendarDays,
  CheckCircle2,
  ChevronsUpDown,
  CircleDot,
  ClipboardList,
  ArrowLeft,
  Bot,
  ChevronDown,
  ChevronRight,
  Minus,
  Command as CommandIcon,
  Database,
  Layers3,
  LayoutDashboard,
  LayoutTemplate,
  LoaderCircle,
  MoreHorizontal,
  MousePointerClick,
  Plus,
  Settings,
  ShieldCheck,
  Sparkles,
  Workflow,
} from "lucide-react"
import type { LucideIcon } from "lucide-react"
import * as React from "react"
import { useState } from "react"
import { Link, Navigate, Route, Routes, useNavigate } from "react-router-dom"
import { Button as UiButton } from "../ui/button"
import { Calendar } from "../ui/calendar"
import { Card as UiCard } from "../ui/card"
import { Checkbox } from "../ui/checkbox"
import {
  Command,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandShortcut,
} from "../ui/command"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from "../ui/dropdown-menu"
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "../ui/accordion"
import {
  Alert as UiAlert,
  AlertDescription as UiAlertDescription,
  AlertTitle as UiAlertTitle,
} from "../ui/alert"
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription,
  AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger,
} from "../ui/alert-dialog"
import { ButtonGroup } from "../ui/button-group"
import { Input } from "../ui/input"
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from "../ui/input-group"
import { InputOTP, InputOTPGroup, InputOTPSlot } from "../ui/input-otp"
import { Label } from "../ui/label"
import { Carousel, CarouselContent, CarouselItem, CarouselNext, CarouselPrevious } from "../ui/carousel"
import {
  Pagination,
  PaginationContent,
  PaginationItem,
  PaginationLink,
  PaginationNext,
  PaginationPrevious,
} from "../ui/pagination"
import { RadioGroup, RadioGroupItem } from "../ui/radio-group"
import { Progress } from "../ui/progress"
import { ResizableHandle, ResizablePanel, ResizablePanelGroup } from "../ui/resizable"
import { ScrollArea } from "../ui/scroll-area"
import { Skeleton } from "../ui/skeleton"
import { Slider } from "../ui/slider"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "../ui/dialog"
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "../ui/empty"
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "../ui/item"
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from "../ui/popover"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "../ui/sheet"
import { Switch } from "../ui/switch"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../ui/table"
import { Tabs, TabsList, TabsTrigger } from "../ui/tabs"
import { ToggleGroup, ToggleGroupItem } from "../ui/toggle-group"
import type { ReactNode } from "react"
import { HeroCard, StepCard, CardHeader, Field, Badge } from "../page"

export default function Gallery() {
  return (
    <Routes>
      <Route index element={<Navigate to="overview" replace />} />
      <Route path="overview" element={<ComponentsOverviewView />} />
      <Route path="forms" element={<ComponentsFormsView />} />
      <Route path="navigation" element={<ComponentsNavigationView />} />
      <Route path="overlays" element={<ComponentsOverlaysView />} />
      <Route path="data" element={<ComponentsDataView />} />
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  )
}

function ComponentsOverviewView() {
  const sections = [
    { title: "Forms", path: "/components/forms", icon: Workflow, description: "Validation, field wrappers, selects, tags, OTP, and staged setup flows.", highlights: ["Validated forms", "Combobox and selects", "Tags, OTP, and PIN inputs"] },
    { title: "Navigation", path: "/components/navigation", icon: LayoutTemplate, description: "Menus, disclosures, split panes, scroll containers, and content carousels.", highlights: ["Menubar and dropdowns", "Context and popover menus", "Resizable and scrollable surfaces"] },
    { title: "Overlays", path: "/components/overlays", icon: MousePointerClick, description: "Dialogs, sheets, drawers, command palette, and toast feedback patterns.", highlights: ["Invite and destructive dialogs", "Sheet and drawer patterns", "Command and sonner usage"] },
    { title: "Data", path: "/components/data", icon: Database, description: "Tables, pagination, calendars, and scheduling-oriented reference screens.", highlights: ["Admin-style tables", "Pagination primitives", "Single-date and range calendars"] },
  ]
  return (
    <section className="page-stack">
      <HeroCard
        badges={["Local component reference", "Organized by workflow"]}
        title="Review the local shadcn/ui library as a set of focused reference pages."
        description="The reference is split into focused routes so teams can review one category at a time and lift patterns from realistic examples instead of a single oversized catalog."
      />
      <section className="notice">
        <p>For the full shadcn/ui reference, visit <a href="https://ui.shadcn.com/" target="_blank" rel="noreferrer">ui.shadcn.com</a>.</p>
        <UiButton asChild variant="outline" size="sm">
          <a href="https://ui.shadcn.com/" target="_blank" rel="noreferrer">
            Open docs <ArrowRight />
          </a>
        </UiButton>
      </section>
      <div className="grid gap-6 @2xl:grid-cols-2 @min-[60rem]:grid-cols-4">
        {sections.map((section) => (
          <section className="card tall" key={section.path}>
            <CardHeader icon={section.icon} title={section.title} description={section.description} />
            <ul className="muted-list">
              {section.highlights.map((item) => <li key={item}>{item}</li>)}
            </ul>
            <UiButton asChild className="mt-auto w-full justify-between">
              <Link to={section.path}>
                Open {section.title} <ArrowRight />
              </Link>
            </UiButton>
          </section>
        ))}
      </div>
      <div className="grid min-w-0 items-start gap-6 xl:grid-cols-2">
        <section className="card">
          <CardHeader title="Surface primitives" description="Reusable primitives still need a small landing area so teams understand the shell and theme language at a glance." />
          <div className="badge-row">
            <Badge>Ready</Badge>
            <Badge variant="secondary">Queued</Badge>
            <Badge variant="outline">Draft</Badge>
            <Badge variant="danger">Blocked</Badge>
          </div>
          <InfoAlert icon={CheckCircle2} title="Everything here ships as local source" description="The generated app owns these examples, so teams can adapt them directly instead of relying on a remote component catalog." />
          <div className="media-tile">Product Hero Media</div>
          <div className="item-list">
            <ItemRow icon={Layers3} title="Application shell" description="Sidebar, app header, auth bootstrap, and local UI source ship together as one coherent starting point." action="Open" />
            <ItemRow icon={Sparkles} title="Theme-aware by default" description="Dark mode follows system preference and the light palette stays readable for day-to-day development." muted />
          </div>
        </section>
        <section className="card">
          <CardHeader title="Loading and empty states" description="Keep a few cross-cutting primitives visible here, then move the deeper walkthroughs into the focused child pages." />
          <div className="badge-row">
            <Badge><LoaderCircle className="spin" /> Syncing</Badge>
            <Badge variant="secondary"><LoaderCircle className="spin" /> Updating</Badge>
            <Badge variant="outline"><LoaderCircle className="spin" /> Loading</Badge>
          </div>
          <SkeletonBlock />
          <EmptyState title="No team members added" description="Invite collaborators when the workspace is ready for shared development." action="Invite collaborators" />
          <EmptyState icon={LoaderCircle} title="Processing request" description="Please wait while we process your request. Do not refresh the page." action="Cancel" variant="outline" spinning />
        </section>
      </div>
    </section>
  )
}

function StarterPicker() {
  const [open, setOpen] = useState(false)
  const [selected, setSelected] = useState("React starter")
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <UiButton variant="outline" className="justify-between">{selected}<ChevronsUpDown /></UiButton>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-(--radix-popover-trigger-width) p-0">
        <Command label="Starter">
          <CommandInput placeholder="Search starters..." />
          <CommandList>
            <CommandEmpty>No starters found.</CommandEmpty>
            <CommandGroup>
              {["React starter", "Vue starter", "templ + htmx", "API only"].map((item) => (
                <CommandItem key={item} onSelect={() => { setSelected(item); setOpen(false) }}>
                  <Blocks /> {item}
                  {selected === item && <CheckCircle2 className="ml-auto" aria-label="Selected" />}
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}

function CheckoutExample() {
  const [seats, setSeats] = useState(8)
  const [cadence, setCadence] = useState("monthly")
  const [submitted, setSubmitted] = useState(false)

  function resetCheckout() {
    setSeats(8)
    setCadence("monthly")
    setSubmitted(false)
  }

  return (
    <UiCard className="min-w-0 px-6">
      <div className="grid gap-2">
        <h2 className="text-lg font-semibold tracking-tight">Checkout and billing fields</h2>
        <p className="text-sm text-muted-foreground">Review billing identity, payment details, address, and order notes on one surface, with the order summary beside them.</p>
      </div>
      <form
        className="grid gap-6 xl:grid-cols-[1.15fr_0.85fr]"
        onSubmit={(event) => { event.preventDefault(); setSubmitted(true) }}
        onReset={resetCheckout}
        onChange={() => setSubmitted(false)}
      >
        <div className="grid min-w-0 content-start gap-6">
          <fieldset className="checkout-fields">
            <legend>Payment Method</legend>
            <p className="text-sm text-muted-foreground">Use sample details for this example.</p>
            <Field label="Name on Card"><input placeholder="John Doe" /></Field>
            <div className="grid grid-cols-3 items-start gap-4">
              <div className="col-span-2 grid gap-3">
                <Field label="Card Number"><input inputMode="numeric" placeholder="1234 5678 9012 3456" /></Field>
                <p className="text-sm text-muted-foreground">Enter your 16-digit number.</p>
              </div>
              <Field label="CVV"><input inputMode="numeric" placeholder="123" /></Field>
            </div>
            <div className="grid grid-cols-2 gap-4">
              <Field label="Month">
                <select defaultValue=""><option disabled value="">MM</option>{Array.from({ length: 12 }, (_, i) => <option key={i}>{String(i + 1).padStart(2, "0")}</option>)}</select>
              </Field>
              <Field label="Year">
                <select defaultValue=""><option disabled value="">YYYY</option>{Array.from({ length: 5 }, (_, i) => <option key={i}>{new Date().getFullYear() + i}</option>)}</select>
              </Field>
            </div>
          </fieldset>
          <hr />
          <fieldset className="checkout-fields">
            <legend>Billing Address</legend>
            <p className="text-sm text-muted-foreground">The billing address associated with your payment method.</p>
            <div className="grid gap-4 md:grid-cols-2">
              <Field label="Street address"><input placeholder="100 Market Street" /></Field>
              <Field label="City"><input placeholder="San Francisco" /></Field>
              <Field label="State / Region"><input placeholder="California" /></Field>
              <Field label="Postal code"><input placeholder="94105" /></Field>
              <Field label="Country"><select><option>United States</option><option>Canada</option></select></Field>
            </div>
            <Label className="check-row rounded-lg border p-3"><Checkbox defaultChecked /> Same as shipping address</Label>
          </fieldset>
          <hr />
          <fieldset className="checkout-fields">
            <legend>Order notes</legend>
            <Field label="Comments"><textarea placeholder="Add purchasing notes or delivery requirements." /></Field>
          </fieldset>
          <div className="flex gap-2">
            <UiButton type="submit">Submit</UiButton>
            <UiButton type="reset" variant="outline">Cancel</UiButton>
          </div>
          {submitted && <p role="status" className="text-sm text-muted-foreground">Example complete. No payment was processed.</p>}
        </div>
        <aside className="grid min-w-0 content-start gap-4 text-sm">
          <div className="grid gap-3 rounded-lg bg-muted/40 p-4">
            <h3 className="mb-1 leading-none font-medium">Order summary</h3>
            <div className="flex justify-between"><span>Starter Kit License</span><span>$299</span></div>
            <div className="flex justify-between"><span>Seats</span><span>{seats}</span></div>
            <div className="flex justify-between"><span>Tax</span><span>$24</span></div>
            <div className="flex justify-between border-t pt-3 text-base font-medium"><span>Total due today</span><span>$323</span></div>
          </div>
          <div className="grid gap-4 rounded-lg bg-muted/40 p-4">
            <h3 className="leading-none font-medium">Purchase controls</h3>
            <div className="grid gap-3">
              <span className="font-medium">Billing cadence</span>
              <p className="text-muted-foreground">Segmented controls work well for pricing or plan cadence selection.</p>
              <ToggleGroup aria-label="Billing cadence" type="single" value={cadence} onValueChange={(value) => { if (value) setCadence(value); setSubmitted(false) }}>
                <ToggleGroupItem value="monthly">Monthly</ToggleGroupItem>
                <ToggleGroupItem value="annual">Annual</ToggleGroupItem>
              </ToggleGroup>
            </div>
            <div className="grid gap-3">
              <span className="font-medium">Seat count</span>
              <p className="text-muted-foreground">Quantity controls belong near checkout and provisioning flows.</p>
              <ButtonGroup aria-label="Seat count">
                <UiButton type="button" variant="outline" size="icon" aria-label="Remove seat" disabled={seats === 1} onClick={() => { setSeats(seats - 1); setSubmitted(false) }}><Minus /></UiButton>
                <output className="grid w-14 place-items-center border">{seats}</output>
                <UiButton type="button" variant="outline" size="icon" aria-label="Add seat" disabled={seats === 25} onClick={() => { setSeats(seats + 1); setSubmitted(false) }}><Plus /></UiButton>
              </ButtonGroup>
            </div>
            <Label className="check-row rounded-lg border p-3"><Checkbox defaultChecked /> Email me receipts and renewal reminders</Label>
          </div>
        </aside>
      </form>
    </UiCard>
  )
}

function ComponentsFormsView() {
  return (
    <section className="page-stack gallery">
      <PageIntro badge="Forms" title="Form and input patterns" description="Validation, selection, token entry, and staged setup examples arranged the way account settings, onboarding, and admin forms usually need them." />
      <CheckoutExample />
      <div className="grid min-w-0 items-start gap-6 xl:grid-cols-2">
        <section className="card">
          <Specimen title="Project setup" description="A compact validated form with text, select, checkbox, and textarea patterns." />
          <div className="form-grid">
            <div className="form-grid two">
              <Field label="Project name"><input defaultValue="GoForj Starter Kit" /></Field>
              <Field label="Starter profile"><select defaultValue="react"><option value="react">React dashboard</option><option value="vue">Vue baseline</option><option value="templ">templ + htmx</option></select></Field>
            </div>
            <Field label="Repository URL"><input defaultValue="github.com/acme/mission-control" /></Field>
            <Field label="Notes"><textarea defaultValue="Generate the app-owned shell, auth pages, settings, and local component references." /></Field>
            <div className="grid gap-2">
              <InfoAlert icon={CheckCircle2} title="Slug is available and route-safe." />
              <InfoAlert icon={CircleDot} title="Frontend URL will be read from generated env defaults." />
            </div>
            <div className="form-actions">
              <Label className="check-row"><Checkbox defaultChecked /> Enable generated auth surfaces</Label>
              <UiButton>Save setup</UiButton>
            </div>
          </div>
        </section>
        <PreferenceControlsDemo />
      </div>
      <section className="card">
        <Specimen title="Staged onboarding" description="Stepper, OTP, and tag-style inputs give teams a starting point for richer flows." />
        <div className="grid cards-3">
          <StepCard step="1" title="Workspace" description="Capture account and project ownership." />
          <StepCard step="2" title="Credentials" description="Collect secrets and service configuration." />
          <StepCard step="3" title="Review" description="Confirm generated routes before launch." />
        </div>
        <OtpPreview value="428916" />
        <div className="tag-row"><Badge>auth</Badge><Badge>web-api</Badge><Badge>scheduler</Badge><Badge>jobs</Badge></div>
      </section>
      <section className="card">
        <Specimen title="Account and project settings" description="Settings forms need validation copy, profile ownership, access controls, and dangerous actions without turning into a wall of inputs." />
        <div className="settings-reference-grid">
          <div className="setting-row">
            <div><strong>Project status</strong><p>Use a dedicated row for simple on or off preferences.</p></div>
            <ToggleRow title="Enabled" description="Project can receive traffic." checked />
          </div>
          <div className="form-grid two">
            <Field label="Project name"><input defaultValue="GoForj Admin" /></Field>
            <Field label="Owner email"><input defaultValue="team@example.com" /></Field>
            <Field label="API token"><CompoundInput prefix="API" value="token_live_4c4c..." action="Copy" /></Field>
            <Field label="Starter profile"><select defaultValue="react"><option value="react">React application shell</option><option value="vue">Vue application shell</option><option value="templ">templ + htmx</option></select></Field>
          </div>
          <div className="form-grid two">
            <InfoAlert icon={ShieldCheck} title="Validation ready" description="Use this pattern for generated profile forms and account settings." />
            <InfoAlert icon={ShieldCheck} title="Deleting a project should require confirmation and a clear destructive action." destructive />
          </div>
        </div>
      </section>
      <div className="grid cards-3">
        <section className="card">
          <Specimen title="Input groups" description="Compound controls for product actions and generated commands." />
          <CompoundInput prefix="forj" value="make:controller checkout" />
          <CompoundInput value="checkout@example.dev" action="Invite" />
          <p>Use these for app-prefixed commands, filters, invite flows, and copy-friendly generated values.</p>
        </section>
        <section className="card">
          <Specimen title="Searchable picker" description="Search for a starter and select it with the keyboard or pointer." />
          <StarterPicker />
        </section>
        <section className="card">
          <Specimen title="Submit states" description="Buttons, destructive actions, and disabled controls in one place." />
          <div className="button-stack">
            <UiButton className="w-full">Create app</UiButton>
            <UiButton className="w-full" variant="outline"><LoaderCircle className="spin" /> Saving changes</UiButton>
            <UiButton className="w-full" variant="destructive">Delete draft</UiButton>
            <UiButton className="w-full" disabled>Waiting for validation</UiButton>
          </div>
        </section>
      </div>
      <div className="grid min-w-0 items-start gap-6 xl:grid-cols-2">
        <section className="card">
          <Specimen title="Identity and access verification" description="OTP, backup PINs, invite tags, and account-security prompts belong together when the flow is about trust and activation." />
          <div className="control-list">
            <div className="setting-row compact">
              <div><strong>Two-factor authentication</strong><p>Verify via email or phone number.</p></div>
              <UiButton variant="outline">Enable</UiButton>
            </div>
            <InfoAlert icon={ShieldCheck} title="Your profile has been verified." />
            <Field label="Invite tags">
              <div className="tag-row bordered"><Badge>admin</Badge><Badge>finance</Badge><Badge>ops</Badge><Input placeholder="Add tag..." /></div>
            </Field>
            <Field label="Email verification">
              <OtpPreview value="" slots={4} />
            </Field>
            <Field label="Backup PIN">
              <OtpPreview value="1482" />
            </Field>
          </div>
        </section>
        <section className="card">
          <Specimen title="Recovery and session controls" description="Keep trusted fallback contacts, recovery routing, and active device actions beside the identity surface instead of burying them inside it." />
          <div className="control-list">
            <div className="form-section">
              <strong>Access recovery</strong>
              <p>Security flows usually need trusted fallback contacts and recovery routing.</p>
              <Field label="Recovery email"><input defaultValue="security@example.com" /></Field>
              <Field label="Recovery phone"><input defaultValue="+1 415 555 0188" /></Field>
              <RadioGroup className="radio-grid" defaultValue="email">
                <Label><RadioGroupItem value="email" /> Email first</Label>
                <Label><RadioGroupItem value="sms" /> SMS first</Label>
              </RadioGroup>
            </div>
            <div className="form-section">
              <strong>Session and device controls</strong>
              <p>Pair switches and device-level actions with account protection surfaces.</p>
              <ToggleRow title="Require device approval" description="New sign-ins must be approved from a trusted session." checked />
              <ToggleRow title="Session timeout" description="Automatically expire inactive sessions after 30 minutes." checked />
              <Item variant="outline">
                <ItemContent>
                  <ItemTitle>MacBook Pro - San Francisco</ItemTitle>
                  <ItemDescription>Last active 2 minutes ago on Chrome 136.</ItemDescription>
                </ItemContent>
                <ItemActions><UiButton variant="outline">Revoke</UiButton></ItemActions>
              </Item>
            </div>
          </div>
        </section>
      </div>
      <EnvironmentControlsDemo />
    </section>
  )
}

function PreferenceControlsDemo() {
  const [themeMode, setThemeMode] = useState("system")
  const [workerLoad, setWorkerLoad] = useState(72)
  const [runtimeMode, setRuntimeMode] = useState("standalone")

  return (
    <section className="card">
      <Specimen title="Preference controls" description="Use switches, radio choices, and sliders for compact settings." />
      <div className="control-list">
        <ToggleRow title="Email digests" description="Send weekly build summaries." checked />
        <ToggleRow title="Deployment alerts" description="Notify when production deploys finish." checked />
        <ToggleRow title="Experimental UI" description="Preview new starter kit patterns." />
      </div>
      <DemoTabs items={["Light", "Dark", "System"]} value={themeMode} onValueChange={setThemeMode} />
      <div className="range-field">
        <div><strong>Queue workers</strong><span>{workerLoad}%</span></div>
        <Slider className="range" value={[workerLoad]} onValueChange={(value) => setWorkerLoad(value[0] ?? workerLoad)} />
      </div>
      <RadioGroup className="radio-grid" value={runtimeMode} onValueChange={setRuntimeMode}>
        <Label><RadioGroupItem value="standalone" /> Standalone binary</Label>
        <Label><RadioGroupItem value="split" /> Split runtime processes</Label>
      </RadioGroup>
    </section>
  )
}

function EnvironmentControlsDemo() {
  const [environment, setEnvironment] = useState("kubernetes")
  const [gpuCount, setGpuCount] = useState(8)
  const [wallpaperTinting, setWallpaperTinting] = useState(true)
  const [heardFrom, setHeardFrom] = useState(["social-media"])
  const [rolloutMode, setRolloutMode] = useState("public")
  const [featureDensity, setFeatureDensity] = useState(64)
  const [setupView, setSetupView] = useState("preview")

  function setBoundedGpuCount(nextCount: number) {
    setGpuCount(Math.max(0, Math.min(64, nextCount)))
  }

  function updateGpuCount(value: string) {
    const parsedCount = Number.parseInt(value, 10)
    setBoundedGpuCount(Number.isFinite(parsedCount) ? parsedCount : 0)
  }

  return (
    <section className="card">
      <Specimen title="Environment controls and staged rollout" description="Radio cards, quantity controls, segmented selection, and staged setup examples work best when they are tied to an actual launch workflow." />
      <div className="grid min-w-0 items-start gap-6 xl:grid-cols-2">
        <div className="control-list">
          <div className="form-section">
            <strong>Compute environment</strong>
            <p>Select the compute environment for your cluster.</p>
            <RadioGroup className="radio-grid" value={environment} onValueChange={setEnvironment}>
              <Label><RadioGroupItem value="kubernetes" /> Kubernetes</Label>
              <Label><RadioGroupItem value="virtual-machine" /> Virtual machine</Label>
            </RadioGroup>
          </div>
          <div className="range-field">
            <div><strong>Number of GPUs</strong><span>{gpuCount}</span></div>
            <div className="quantity-row">
              <UiButton variant="outline" type="button" disabled={gpuCount === 0} onClick={() => setBoundedGpuCount(gpuCount - 1)}>-</UiButton>
              <Input inputMode="numeric" value={gpuCount} onChange={(event) => updateGpuCount(event.target.value)} />
              <UiButton variant="outline" type="button" disabled={gpuCount === 64} onClick={() => setBoundedGpuCount(gpuCount + 1)}>+</UiButton>
            </div>
          </div>
          <Item variant="outline" size="sm">
            <ItemContent>
              <ItemTitle>Wallpaper tinting</ItemTitle>
              <ItemDescription>Allow the wallpaper to be tinted.</ItemDescription>
            </ItemContent>
            <ItemActions><Switch checked={wallpaperTinting} onCheckedChange={setWallpaperTinting} /></ItemActions>
          </Item>
          <Field label="How did you hear about us?">
            <ToggleGroup type="multiple" spacing={2} className="w-full flex-wrap" variant="outline" value={heardFrom} onValueChange={setHeardFrom}>
              <ToggleGroupItem value="social-media">Social media</ToggleGroupItem>
              <ToggleGroupItem value="search-engine">Search engine</ToggleGroupItem>
              <ToggleGroupItem value="referral">Referral</ToggleGroupItem>
              <ToggleGroupItem value="other">Other</ToggleGroupItem>
            </ToggleGroup>
          </Field>
        </div>
        <div className="control-list">
          <div className="form-section">
            <strong>Rollout controls</strong>
            <p>Use sliders and segmented controls to tune staged releases and internal launches.</p>
            <DemoTabs items={["Internal", "Public"]} value={rolloutMode} onValueChange={setRolloutMode} />
            <div className="range-field">
              <div><strong>Feature density</strong><span>{featureDensity}%</span></div>
              <Slider className="range" value={[featureDensity]} onValueChange={(value) => setFeatureDensity(value[0] ?? featureDensity)} />
            </div>
          </div>
          <div className="stepper-list">
            <StepCard step="1" title="Choose the shell" description={`Use ${environment === "kubernetes" ? "cluster" : "machine"} routing for the app shell.`} compact />
            <StepCard step="2" title="Connect auth" description={rolloutMode === "public" ? "Sign-in, me lookup, and logout." : "Restrict access to internal users."} compact />
            <StepCard step="3" title="Ship the first workflow" description={wallpaperTinting ? "Replace examples with tinted product surfaces." : "Replace examples with product behavior."} compact />
          </div>
          <UiCard className="grid gap-3 p-4">
            <div className="flex items-center justify-between gap-4 text-sm"><strong>Project setup</strong><span className="text-muted-foreground">{featureDensity}%</span></div>
            <Progress value={featureDensity} />
            <DemoTabs items={["Preview", "Logs", "Metrics"]} value={setupView} onValueChange={setSetupView} />
          </UiCard>
        </div>
      </div>
    </section>
  )
}

function PagePicker() {
  const [open, setOpen] = useState(false)
  const navigate = useNavigate()
  const pages = [
    ["Dashboard", "/"],
    ["Components overview", "/components/overview"],
    ["Profile settings", "/settings/profile"],
    ["Password settings", "/settings/password"],
  ]
  return (
    <>
      <UiButton variant="outline" onClick={() => setOpen(true)}><CommandIcon /> Find a page</UiButton>
      <CommandDialog open={open} onOpenChange={setOpen} title="Find a page">
        <CommandInput placeholder="Search pages..." />
        <CommandList>
          <CommandEmpty>No pages found.</CommandEmpty>
          <CommandGroup>
            {pages.map(([name, path]) => (
              <CommandItem key={path} onSelect={() => { setOpen(false); navigate(path) }}>
                {name}<CommandShortcut>↵</CommandShortcut>
              </CommandItem>
            ))}
          </CommandGroup>
        </CommandList>
      </CommandDialog>
    </>
  )
}

function ComponentsNavigationView() {
  return (
    <section className="page-stack gallery">
      <PageIntro badge="Navigation" title="Navigation and layout patterns" description="Menus, action bars, resizable panes, and scroll surfaces shown together in common application layouts." />
      <NavigationToolbarDemo />
      <div className="grid min-w-0 items-start gap-6 xl:grid-cols-2">
        <section className="card">
          <Specimen title="DropdownMenu" also={["Button"]} description="Dropdown-style actions for tables and lists." />
          <DropdownMenu>
            <DropdownMenuTrigger asChild><UiButton variant="outline">Row actions</UiButton></DropdownMenuTrigger>
            <DropdownMenuContent>
              <DropdownMenuItem>Open</DropdownMenuItem>
              <DropdownMenuItem>Duplicate</DropdownMenuItem>
              <DropdownMenuItem>Archive</DropdownMenuItem>
              <DropdownMenuItem variant="destructive">Delete</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </section>
        <section className="card">
          <Specimen title="Sidebar group" description="Use grouped destinations when a workflow owns several child routes." />
          <ItemGroup className="rounded-lg border">
            <Item size="sm" variant="muted"><ItemMedia><LayoutDashboard /></ItemMedia><ItemContent><ItemTitle>Dashboard</ItemTitle></ItemContent></Item>
            <Item size="sm"><ItemMedia><Blocks /></ItemMedia><ItemContent><ItemTitle>Components</ItemTitle></ItemContent></Item>
            <Item size="sm"><ItemContent className="pl-7"><ItemTitle>Forms</ItemTitle></ItemContent></Item>
            <Item size="sm"><ItemContent className="pl-7"><ItemTitle>Navigation</ItemTitle></ItemContent></Item>
            <Item size="sm"><ItemContent className="pl-7"><ItemTitle>Data</ItemTitle></ItemContent></Item>
            <Item size="sm"><ItemMedia><Settings /></ItemMedia><ItemContent><ItemTitle>Settings</ItemTitle></ItemContent></Item>
          </ItemGroup>
        </section>
        <section className="card">
          <Specimen title="Command menu" description="Find a destination and press Enter to open it." />
          <PagePicker />
        </section>
      </div>
      <section className="card">
        <Specimen title="Breadcrumbs, tabs, and pagination" description="Keep repeated navigation controls predictable across operational screens." />
        <div className="breadcrumb demo"><span>Application</span><ChevronRight /><span>Components</span><ChevronRight /><strong>Navigation</strong></div>
        <DemoTabs items={["Overview", "Activity", "Settings"]} />
        <DemoPagination />
      </section>
      <div className="grid cards-3">
        <section className="card">
          <Specimen title="Dropdown menu" description="A compact action list for app-owned rows and cards." />
          <DropdownMenu>
            <DropdownMenuTrigger asChild><UiButton variant="outline">Open actions</UiButton></DropdownMenuTrigger>
            <DropdownMenuContent>
              <DropdownMenuItem>Open app<DropdownMenuShortcut>Enter</DropdownMenuShortcut></DropdownMenuItem>
              <DropdownMenuItem>Copy command<DropdownMenuShortcut>CMD C</DropdownMenuShortcut></DropdownMenuItem>
              <DropdownMenuItem>View logs<DropdownMenuShortcut>L</DropdownMenuShortcut></DropdownMenuItem>
              <DropdownMenuItem variant="destructive">Archive app<DropdownMenuShortcut>DEL</DropdownMenuShortcut></DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </section>
        <section className="card">
          <Specimen title="Split panes" description="Use side-by-side navigation for builders and configuration flows." />
          <ResizablePanelGroup className="min-h-48 rounded-lg border" orientation="horizontal">
            <ResizablePanel defaultSize={40} minSize={30}>
              <ItemGroup className="p-3">
                <Item size="sm"><ItemContent><ItemTitle>Routes</ItemTitle></ItemContent></Item>
                {["/checkout", "/orders", "/settings"].map((route) => (
                  <Item key={route} size="sm"><ItemContent><ItemDescription>{route}</ItemDescription></ItemContent></Item>
                ))}
              </ItemGroup>
            </ResizablePanel>
            <ResizableHandle withHandle />
            <ResizablePanel defaultSize={60}>
              <div className="grid gap-2 p-4">
                <strong>Preview</strong>
                <p className="text-sm text-muted-foreground">Selected route metadata, middleware, and controller details.</p>
              </div>
            </ResizablePanel>
          </ResizablePanelGroup>
        </section>
        <section className="card">
          <Specimen title="Scrollable activity" description="Constrained lists keep dense operational UI from taking over the page." />
          <ScrollArea className="h-48 rounded-lg border">
            <ItemGroup>
              {["Built marketplace", "Migrated database", "Restarted scheduler", "Generated CheckoutController", "Published OpenAPI index"].map((item) => (
                <Item key={item} size="sm"><ItemMedia><CircleDot /></ItemMedia><ItemContent><ItemTitle>{item}</ItemTitle></ItemContent></Item>
              ))}
            </ItemGroup>
          </ScrollArea>
        </section>
      </div>
      <section className="card">
        <Specimen title="Accordion and disclosure patterns" description="Use smaller disclosures for advanced settings, environment details, and inline help." />
        <Accordion type="single" defaultValue="examples" collapsible>
          <AccordionItem value="examples"><AccordionTrigger>When should examples stay in the app?</AccordionTrigger><AccordionContent><p>Keep examples that act as a useful scaffold for your team, then delete the rest once product-specific replacements exist.</p></AccordionContent></AccordionItem>
          <AccordionItem value="sidebar"><AccordionTrigger>What about the sidebar family?</AccordionTrigger><AccordionContent><p>The generated app shell is already the primary sidebar example, so this page focuses on supporting navigation around it.</p></AccordionContent></AccordionItem>
          <AccordionItem value="commands"><AccordionTrigger>Where should command actions go?</AccordionTrigger><AccordionContent><p>Expose app navigation in the command menu and keep destructive operations in explicit confirmation flows.</p></AccordionContent></AccordionItem>
        </Accordion>
      </section>
      <section className="card">
        <Specimen title="Card carousel" description="Horizontal navigation works well for quick app or runtime selection." />
        <Carousel className="mx-12">
          <CarouselContent>
            {["Default app", "Marketplace", "Backstage", "Analytics"].map((item, index) => (
              <CarouselItem className="basis-full md:basis-1/2 lg:basis-1/3" key={item}>
                <UiCard className={index === 1 ? "border-primary bg-primary text-primary-foreground p-4" : "p-4"}>
                  <strong>{item}</strong>
                  <span className="text-sm opacity-70">{index === 0 ? "cmd/app" : `cmd/${item.toLowerCase()}`}</span>
                </UiCard>
              </CarouselItem>
            ))}
          </CarouselContent>
          <CarouselPrevious />
          <CarouselNext />
        </Carousel>
      </section>
    </section>
  )
}

function NavigationToolbarDemo() {
  const [position, setPosition] = useState(0)
  const page = position + 1
  const [copilotEnabled, setCopilotEnabled] = useState(false)
  const [status, setStatus] = useState("")
  const destinations = ["Dashboard", "Components", "Navigation"]

  function move(nextPosition: number) {
    const boundedPosition = Math.max(0, Math.min(destinations.length - 1, nextPosition))
    setPosition(boundedPosition)
    setStatus(`${destinations[boundedPosition]} selected.`)
  }

  function runAction(action: string) {
    setStatus(`${action} queued for ${destinations[position]}.`)
  }

  return (
    <section className="card">
      <Specimen title="ButtonGroup" description="Joins related buttons into a single segmented control. Use for toolbars, pagination, and split actions." also={["Button"]} />
      <div className="toolbar-row">
        <UiButton variant="outline" size="icon-sm" aria-label="Back" onClick={() => move(position - 1)}><ArrowLeft /></UiButton>
        <ButtonGroup>
          <UiButton size="sm" variant="outline" onClick={() => runAction("Archive")}>Archive</UiButton>
          <UiButton size="sm" variant="outline" onClick={() => runAction("Report")}>Report</UiButton>
        </ButtonGroup>
        <ButtonGroup>
          <UiButton size="sm" variant="outline" onClick={() => runAction("Snooze")}>Snooze</UiButton>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <UiButton variant="outline" size="icon-sm" aria-label="More actions"><MoreHorizontal /></UiButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem onClick={() => runAction("Duplicate")}>Duplicate</DropdownMenuItem>
              <DropdownMenuItem onClick={() => runAction("Copy link")}>Copy link</DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem variant="destructive" onClick={() => runAction("Delete")}>Delete</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </ButtonGroup>
      </div>
      <div className="toolbar-row">
        <ButtonGroup>
          {[1, 2, 3].map((number) => (
            <UiButton key={number} variant="outline" size="icon-sm" aria-current={page === number ? "page" : undefined} onClick={() => move(number - 1)}>{number}</UiButton>
          ))}
        </ButtonGroup>
        <ButtonGroup>
          <UiButton variant="outline" size="icon-sm" aria-label="Previous page" disabled={page === 1} onClick={() => move(position - 1)}><ArrowLeft /></UiButton>
          <UiButton variant="outline" size="icon-sm" aria-label="Next page" disabled={page === 3} onClick={() => move(position + 1)}><ArrowRight /></UiButton>
        </ButtonGroup>
        <ButtonGroup>
          <UiButton size="sm" variant={copilotEnabled ? "default" : "outline"} onClick={() => {
            setCopilotEnabled((value) => !value)
            setStatus(copilotEnabled ? "Copilot disabled." : "Copilot enabled.")
          }}><Bot /> Copilot</UiButton>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <UiButton variant="outline" size="icon-sm" aria-label="Choose assistant"><ChevronDown /></UiButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuLabel>Assistant mode</DropdownMenuLabel>
              <DropdownMenuItem onClick={() => runAction("Review mode")}>Review mode</DropdownMenuItem>
              <DropdownMenuItem onClick={() => runAction("Scaffold mode")}>Scaffold mode</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </ButtonGroup>
      </div>
      <p className="toolbar-status empty:sr-only" aria-live="polite">{status}</p>
    </section>
  )
}

function ComponentsOverlaysView() {
  const [archived, setArchived] = useState(false)
  return (
    <section className="page-stack gallery">
      <PageIntro badge="Overlays" title="Dialogs, sheets, and popovers" description="Invite a teammate, confirm a destructive action, or inspect notifications with dialogs and side panels." />
      <div className="grid items-start gap-6 @2xl:grid-cols-2 @min-[60rem]:grid-cols-3">
        <section className="card">
          <Specimen title="Dialog" also={["Input", "Label", "Button"]} description="A centered modal keeps focus on a short task, such as inviting a teammate by email." />
          <Dialog>
            <DialogTrigger asChild><UiButton variant="outline">Open invite dialog</UiButton></DialogTrigger>
            <DialogContent>
              <DialogHeader>
                <DialogTitle>Invite teammate</DialogTitle>
                <DialogDescription>Send an invite to join this GoForj workspace.</DialogDescription>
              </DialogHeader>
              <Field label="Email"><input defaultValue="dev@example.com" /></Field>
              <DialogFooter>
                <UiButton>Send invite</UiButton>
              </DialogFooter>
            </DialogContent>
          </Dialog>
        </section>
        <section className="card">
          <Specimen title="AlertDialog" also={["Button"]} description="Ask for confirmation before archiving a project. Cancel returns to the current page." />
          <AlertDialog>
            <AlertDialogTrigger asChild><UiButton variant="outline">{archived ? "Restore project" : "Archive project"}</UiButton></AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>{archived ? "Restore project?" : "Archive project?"}</AlertDialogTitle>
                <AlertDialogDescription>{archived ? "Return this example to the active list." : "You can restore this example at any time."}</AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction onClick={() => setArchived(!archived)}>{archived ? "Restore" : "Archive"}</AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </section>
        <section className="card">
          <Specimen title="Sheet" also={["Item", "Button"]} description="A right-side panel for operational messages." />
          <Sheet>
            <SheetTrigger asChild><UiButton variant="outline">Open notifications</UiButton></SheetTrigger>
            <SheetContent>
              <SheetHeader>
                <SheetTitle>Notifications</SheetTitle>
                <SheetDescription>Recent activity from local development.</SheetDescription>
              </SheetHeader>
              <ItemGroup className="px-4">
                {["Deployment complete", "Password updated", "Queue worker restarted"].map((item) => (
                  <Item key={item} size="sm"><ItemContent><ItemTitle>{item}</ItemTitle></ItemContent><ItemActions><span className="text-sm text-muted-foreground">now</span></ItemActions></Item>
                ))}
              </ItemGroup>
            </SheetContent>
          </Sheet>
        </section>
        <section className="card">
          <Specimen title="Popover" description="Use popovers for small contextual summaries without leaving the page." />
          <Popover>
            <PopoverTrigger asChild><UiButton variant="outline">Inspect deployment</UiButton></PopoverTrigger>
            <PopoverContent align="start">
              <PopoverHeader>
                <PopoverTitle>Production API</PopoverTitle>
                <PopoverDescription>Healthy, 128 requests in the last hour, p95 latency under 80ms.</PopoverDescription>
              </PopoverHeader>
            </PopoverContent>
          </Popover>
        </section>
      </div>
    </section>
  )
}

function ComponentsDataView() {
  const [filter, setFilter] = useState("")
  const [sortAsc, setSortAsc] = useState(true)
  const rows = [
    { name: "Dashboard shell", status: "Ready", owner: "Frontend", route: "/", updated: "Just now" },
    { name: "Auth screens", status: "Draft", owner: "Platform", route: "/login", updated: "2h ago" },
    { name: "Metrics cards", status: "Blocked", owner: "API", route: "/metrics", updated: "Yesterday" },
    { name: "Components gallery", status: "Ready", owner: "Frontend", route: "/components", updated: "15m ago" },
    { name: "Settings view", status: "Draft", owner: "Platform", route: "/settings", updated: "1d ago" },
  ]
  const filtered = rows
    .filter((row) => `${row.name} ${row.status} ${row.owner} ${row.route}`.toLowerCase().includes(filter.toLowerCase()))
    .sort((a, b) => sortAsc ? a.name.localeCompare(b.name) : b.name.localeCompare(a.name))

  return (
    <section className="page-stack gallery">
      <PageIntro badge="Data" title="Tables, pagination, and dates" description="Reference patterns for resource indexes, operational reporting, scheduling, and review workflows." />
      <div className="grid gap-4 @3xl:grid-cols-3">
        <MetricCard label="Indexed resources" value="128" detail="Routes, screens, and generated surfaces tracked by the shell." />
        <MetricCard label="Ready to ship" value="42" detail="Resources currently in a production-ready state." />
        <MetricCard label="Scheduled windows" value="3" detail="Upcoming launches, cutovers, or maintenance windows." />
      </div>
      <section className="card">
        <Specimen title="Component readiness" description="A dense operational table with filter, status badges, and sortable labels." aside={<UiButton variant="outline" onClick={() => setSortAsc((value) => !value)}>Sort {sortAsc ? "Z-A" : "A-Z"}</UiButton>} />
        <div className="table-tools"><Input value={filter} onChange={(event) => setFilter(event.target.value)} placeholder="Filter rows" /></div>
        <Table>
          <TableHeader><TableRow><TableHead>Name</TableHead><TableHead>Status</TableHead><TableHead>Owner</TableHead><TableHead>Route</TableHead><TableHead>Updated</TableHead></TableRow></TableHeader>
          <TableBody>
            {filtered.map((row) => (
              <TableRow key={row.name}>
                <TableCell>{row.name}</TableCell>
                <TableCell><Badge variant={row.status === "Blocked" ? "danger" : row.status === "Draft" ? "secondary" : "default"}>{row.status}</Badge></TableCell>
                <TableCell>{row.owner}</TableCell>
                <TableCell><code>{row.route}</code></TableCell>
                <TableCell>{row.updated}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
        <div className="table-footer">
          <span>Showing {filtered.length} of {rows.length} workflows</span>
          <DemoPagination pages={2} />
        </div>
      </section>
      <div className="grid min-w-0 items-start gap-6 xl:grid-cols-2">
        <section className="card">
          <Specimen title="Audit log" description="Dense event streams need subdued chrome, clear status emphasis, and predictable row rhythm." aside={<Badge variant="outline">Realtime</Badge>} />
          <Table>
            <TableHeader><TableRow><TableHead>Event</TableHead><TableHead>Actor</TableHead><TableHead>Status</TableHead><TableHead>Time</TableHead></TableRow></TableHeader>
            <TableBody>
              {[
                ["Generated controller", "atlas", "Ready", "now"],
                ["Restarted worker", "admin", "Ready", "4m ago"],
                ["Migration failed", "deploy", "Blocked", "12m ago"],
                ["Published API index", "builder", "Draft", "28m ago"],
              ].map(([event, actor, status, time]) => (
                <TableRow key={event}>
                  <TableCell>{event}</TableCell>
                  <TableCell>{actor}</TableCell>
                  <TableCell><Badge variant={status === "Blocked" ? "danger" : status === "Draft" ? "secondary" : "default"}>{status}</Badge></TableCell>
                  <TableCell>{time}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </section>
        <section className="card">
          <Specimen title="Invoice summary" description="Financial tables need stronger row separation and right-aligned values." aside={<UiButton variant="outline">Download all</UiButton>} />
          <Table>
            <TableHeader><TableRow><TableHead>Invoice</TableHead><TableHead>Customer</TableHead><TableHead>State</TableHead><TableHead>Amount</TableHead><TableHead /></TableRow></TableHeader>
            <TableBody>
              {[
                ["INV-1001", "Acme Labs", "Paid", "$299"],
                ["INV-1002", "Northstar", "Open", "$499"],
                ["INV-1003", "Launchpad", "Void", "$0"],
              ].map(([number, customer, state, amount]) => (
                <TableRow key={number}>
                  <TableCell>{number}</TableCell>
                  <TableCell>{customer}</TableCell>
                  <TableCell><Badge variant={state === "Void" ? "secondary" : "outline"}>{state}</Badge></TableCell>
                  <TableCell>{amount}</TableCell>
                  <TableCell><UiButton variant="ghost">View</UiButton></TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </section>
      </div>
      <div className="grid min-w-0 items-start gap-6 xl:grid-cols-2">
        <section className="card">
          <Specimen title="Calendar schedule" description="Calendar blocks help teams review generated schedules and releases." />
          <CalendarBlock />
        </section>
        <section className="card">
          <Specimen title="Runtime distribution" description="Compact lists make app-scoped operational data easy to scan." />
          <div className="item-list">
            <ItemRow icon={BarChart3} title="HTTP runtime" description="24 routes registered, 18.2k requests in the last hour." action="Inspect" />
            <ItemRow icon={Workflow} title="Jobs runtime" description="128 queued jobs, 12 retries, 3 failed after max attempts." action="Open" />
            <ItemRow icon={CalendarDays} title="Scheduler runtime" description="9 schedules active, next run in 12 minutes." muted />
          </div>
        </section>
      </div>
      <div className="grid min-w-0 items-start gap-6 xl:grid-cols-2">
        <EmptyState icon={ClipboardList} title="No pending reviews" description="Filtered result sets should provide a clear next action." action="Create review" />
        <section className="card"><Specimen title="Skeleton loading" description="Use compact loading states before data arrives." /><SkeletonBlock /></section>
      </div>
      <section className="card">
        <Specimen title="Reporting snapshots" description="Small summary cards help table and calendar sections feel like a dashboard instead of isolated widgets." />
        <div className="grid cards-3">
          <MetricCard label="Daily events" value="18.4k" detail="Across API, auth, and renderer flows." />
          <MetricCard label="Failed jobs" value="12" detail="Down from 31 after the last deploy." />
          <MetricCard label="Median latency" value="84ms" detail="Healthy for the current load profile." />
        </div>
      </section>
    </section>
  )
}

function Specimen({ title, description, also, aside }: {
  title: string
  description: string
  also?: string[]
  aside?: ReactNode
}) {
  return (
    <div className="grid gap-3">
      <header className="-mx-4 -mt-4 mb-1 flex min-h-12 flex-wrap items-center justify-between gap-2 border-b px-4 py-2.5">
        <h2>{title}</h2>
        {aside}
      </header>
      <p>{description}</p>
      {also && <p>Composes with {also.map((name) => <code key={name} className="ml-1">{name}</code>)}</p>}
    </div>
  )
}

function PageIntro({ badge, title, description }: { badge: string; title: string; description: string }) {
  return (
    <UiCard className="gap-3 border-border/60 px-6">
      <div className="flex flex-wrap gap-2"><Badge>Components</Badge><Badge variant="outline">{badge}</Badge></div>
      <h1 className="text-2xl leading-none font-semibold tracking-tight">{title}</h1>
      <p className="max-w-3xl text-muted-foreground">{description}</p>
    </UiCard>
  )
}

function CompoundInput({ prefix, value, action, placeholder }: { prefix?: string; value?: string; action?: string; placeholder?: string }) {
  return (
    <InputGroup>
      {prefix ? <InputGroupAddon><span>{prefix}</span></InputGroupAddon> : null}
      <InputGroupInput defaultValue={value} placeholder={placeholder} />
      {action ? <InputGroupAddon align="inline-end"><InputGroupButton variant="outline">{action}</InputGroupButton></InputGroupAddon> : null}
    </InputGroup>
  )
}

function OtpPreview({ value, slots = value.length }: { value: string; slots?: number }) {
  const [otpValue, setOtpValue] = useState(value)

  return (
    <InputOTP maxLength={slots} value={otpValue} onChange={setOtpValue}>
      <InputOTPGroup>
        {Array.from({ length: slots }, (_, index) => <InputOTPSlot key={index} index={index} />)}
      </InputOTPGroup>
    </InputOTP>
  )
}

function InfoAlert({ icon: Icon, title, description, destructive = false }: { icon: LucideIcon; title: string; description?: string; destructive?: boolean }) {
  return (
    <UiAlert variant={destructive ? "destructive" : "default"}>
      <Icon />
      <UiAlertTitle className="line-clamp-none">{title}</UiAlertTitle>
      {description ? <UiAlertDescription>{description}</UiAlertDescription> : null}
    </UiAlert>
  )
}

function ItemRow({ icon: Icon, title, description, action, muted = false }: { icon: LucideIcon; title: string; description: string; action?: string; muted?: boolean }) {
  return (
    <Item variant={muted ? "muted" : "outline"}>
      <ItemMedia variant="icon"><Icon /></ItemMedia>
      <ItemContent>
        <ItemTitle>{title}</ItemTitle>
        <ItemDescription>{description}</ItemDescription>
      </ItemContent>
      {action ? <ItemActions><UiButton variant="ghost">{action}</UiButton></ItemActions> : null}
    </Item>
  )
}

function EmptyState({ icon: Icon, title, description, action, variant = "primary", spinning = false }: { icon?: LucideIcon; title: string; description: string; action: string; variant?: "primary" | "outline"; spinning?: boolean }) {
  return (
    <Empty>
      <EmptyHeader>
        <EmptyMedia variant="icon">
        {Icon ? <Icon className={spinning ? "spin" : undefined} /> : <AvatarStack />}
        </EmptyMedia>
        <EmptyTitle>{title}</EmptyTitle>
        <EmptyDescription>{description}</EmptyDescription>
      </EmptyHeader>
      <EmptyContent>
        <UiButton variant={variant === "outline" ? "outline" : "default"}>{variant === "primary" ? <Plus /> : null} {action}</UiButton>
      </EmptyContent>
    </Empty>
  )
}

function MetricCard({ label, value, detail }: { label: string; value: string; detail: string }) {
  return (
    <UiCard className="px-6">
      <div className="grid gap-1">
        <span className="text-sm text-muted-foreground">{label}</span>
        <strong className="text-2xl font-semibold tracking-tight">{value}</strong>
      </div>
      <p className="text-sm text-muted-foreground">{detail}</p>
    </UiCard>
  )
}

function CalendarBlock() {
  return <Calendar className="rounded-md border" defaultMonth={new Date(2026, 5, 1)} mode="single" selected={new Date(2026, 5, 12)} />
}

function AvatarStack() {
  return (
    <div className="avatar-stack" aria-hidden="true">
      <img src="https://github.com/shadcn.png" alt="" />
      <img src="https://github.com/maxleiter.png" alt="" />
      <img src="https://github.com/evilrabbit.png" alt="" />
    </div>
  )
}

function SkeletonBlock() {
  return (
    <div className="grid gap-3">
      <Skeleton className="h-3 w-1/2" />
      <Skeleton className="h-3 w-3/4" />
      <Skeleton className="h-3 w-2/3" />
      <div className="flex items-center gap-2 text-sm text-muted-foreground"><LoaderCircle className="spin" /> Loading primitives fit into any shell.</div>
    </div>
  )
}

function tabValue(item: string) {
  return item.toLowerCase().replace(/\s+/g, "-")
}

function DemoTabs({ items, value, onValueChange }: { items: string[]; value?: string; onValueChange?: (value: string) => void }) {
  return (
    <Tabs className="tabs" value={value} defaultValue={value ? undefined : tabValue(items[0])} onValueChange={onValueChange}>
      <TabsList>
        {items.map((item) => <TabsTrigger key={item} value={tabValue(item)}>{item}</TabsTrigger>)}
      </TabsList>
    </Tabs>
  )
}

function DemoPagination({ pages = 3, page = 1, onPageChange }: { pages?: number; page?: number; onPageChange?: (page: number) => void }) {
  const [internalPage, setInternalPage] = useState(page)
  const currentPage = onPageChange ? page : internalPage

  function selectPage(event: React.MouseEvent<HTMLAnchorElement>, nextPage: number) {
    event.preventDefault()
    const boundedPage = Math.max(1, Math.min(pages, nextPage))
    if (onPageChange) {
      onPageChange(boundedPage)
      return
    }
    setInternalPage(boundedPage)
  }

  return (
    <Pagination className="pagination compact">
      <PaginationContent>
        <PaginationItem>
          <PaginationPrevious
            className={currentPage === 1 ? "pointer-events-none opacity-50" : undefined}
            href="#"
            onClick={(event) => selectPage(event, currentPage - 1)}
          />
        </PaginationItem>
        {Array.from({ length: pages }, (_, index) => (
          <PaginationItem key={index}>
            <PaginationLink href="#" isActive={index + 1 === currentPage} onClick={(event) => selectPage(event, index + 1)}>{index + 1}</PaginationLink>
          </PaginationItem>
        ))}
        <PaginationItem>
          <PaginationNext
            className={currentPage === pages ? "pointer-events-none opacity-50" : undefined}
            href="#"
            onClick={(event) => selectPage(event, currentPage + 1)}
          />
        </PaginationItem>
      </PaginationContent>
    </Pagination>
  )
}

function ToggleRow({ title, description, checked = false }: { title: string; description: string; checked?: boolean }) {
  return (
    <Item variant="outline" size="sm">
      <ItemContent>
        <ItemTitle>{title}</ItemTitle>
        <ItemDescription>{description}</ItemDescription>
      </ItemContent>
      <ItemActions><Switch defaultChecked={checked} /></ItemActions>
    </Item>
  )
}
