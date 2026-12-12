import type { LucideIcon } from "lucide-react"
import * as React from "react"
import { ReactNode } from "react"
import { Badge as UiBadge } from "./ui/badge"
import {
  Card as UiCard,
  CardAction as UiCardAction,
  CardDescription as UiCardDescription,
  CardHeader as UiCardHeader,
  CardTitle as UiCardTitle,
} from "./ui/card"
import { Input } from "./ui/input"
import { Label } from "./ui/label"
import { NativeSelect } from "./ui/native-select"
import { Item, ItemContent, ItemDescription, ItemMedia, ItemTitle } from "./ui/item"
import { Textarea } from "./ui/textarea"

export function HeroCard({ badges, title, description, dashboard = false }: { badges: [string, string]; title: string; description: string; dashboard?: boolean }) {
  return (
    <UiCard className="gap-4 overflow-hidden px-6 py-12 md:px-8 md:py-14">
      <div className="flex flex-wrap items-center gap-2">
        <UiBadge className={dashboard ? "border-primary/20 bg-primary/10 text-primary hover:bg-primary/15" : undefined}>{badges[0]}</UiBadge>
        <UiBadge variant="outline">{badges[1]}</UiBadge>
      </div>
      <div className="grid max-w-3xl gap-3">
        <h1 className={dashboard ? "text-3xl font-semibold leading-tight tracking-tight @3xl:text-5xl" : "text-3xl font-semibold tracking-tight @3xl:text-4xl"}>{title}</h1>
        <p className="max-w-2xl text-base text-muted-foreground">{description}</p>
      </div>
    </UiCard>
  )
}

export function StepCard({ step, title, description, compact = false }: { step: string; title: string; description: ReactNode; compact?: boolean }) {
  return (
    <Item variant="outline" size={compact ? "sm" : "default"}>
      <ItemMedia>
        <UiBadge variant="secondary">{step}</UiBadge>
      </ItemMedia>
      <ItemContent>
        <ItemTitle>{title}</ItemTitle>
        <ItemDescription className="line-clamp-none">{description}</ItemDescription>
      </ItemContent>
    </Item>
  )
}

export function CardHeader({ icon: Icon, title, description, aside }: { icon?: LucideIcon; title: string; description?: string; aside?: ReactNode }) {
  return (
    <UiCardHeader className="card-header">
      <div>
        {Icon ? <div className="title-row"><Icon /><UiCardTitle>{title}</UiCardTitle></div> : <UiCardTitle>{title}</UiCardTitle>}
        {description ? <UiCardDescription>{description}</UiCardDescription> : null}
      </div>
      {aside ? <UiCardAction>{aside}</UiCardAction> : null}
    </UiCardHeader>
  )
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
  const id = React.useId()
  if (!React.isValidElement<{ id?: string }>(children) || (children.type !== "input" && children.type !== "textarea" && children.type !== "select")) {
    return <div className="field" role="group" aria-labelledby={id}><span id={id} className="font-medium">{label}</span>{children}</div>
  }

  const inputId = children.props.id ?? id
  return (
    <div className="field">
      <Label htmlFor={inputId}>{label}</Label>
      {renderFieldControl(React.cloneElement(children, { id: inputId }))}
    </div>
  )
}

export function Badge({ children, variant = "default" }: { children: ReactNode; variant?: "default" | "secondary" | "outline" | "danger" }) {
  return <UiBadge variant={variant === "danger" ? "destructive" : variant}>{children}</UiBadge>
}

function renderFieldControl(children: React.ReactElement): ReactNode {
  if (children.type === "input") {
    const props = children.props as React.ComponentProps<"input">
    if (props.type === "checkbox" || props.type === "radio" || props.type === "range") {
      return children
    }
    return <Input {...props} />
  }

  if (children.type === "textarea") {
    return <Textarea {...(children.props as React.ComponentProps<"textarea">)} />
  }

  if (children.type === "select") {
    const { size: _size, ...props } = children.props as React.ComponentProps<"select">
    return <NativeSelect {...props} />
  }

  return children
}
