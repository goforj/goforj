import type { LucideIcon } from "lucide-react"
import * as React from "react"
import { ReactNode } from "react"
import { Badge as UiBadge } from "./ui/badge"
import {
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

export function HeroCard({ badges, title, description, firstVariant = "default", children }: { badges: string[]; title: string; description: string; firstVariant?: "default" | "secondary"; children?: ReactNode }) {
  return (
    <section className="hero-card">
      <div className="badge-row">{badges.map((badge, index) => <Badge key={badge} variant={index === 0 ? firstVariant : "outline"}>{badge}</Badge>)}</div>
      <h1>{title}</h1>
      <p>{description}</p>
      {children}
    </section>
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
  return <Label className="field"><span>{label}</span>{renderFieldControl(children)}</Label>
}

export function Badge({ children, variant = "default" }: { children: ReactNode; variant?: "default" | "secondary" | "outline" | "danger" }) {
  return <UiBadge variant={variant === "danger" ? "destructive" : variant}>{children}</UiBadge>
}

function renderFieldControl(children: ReactNode): ReactNode {
  if (!React.isValidElement(children)) {
    return children
  }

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
