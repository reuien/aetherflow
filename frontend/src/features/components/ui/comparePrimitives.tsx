import { cva, type VariantProps } from 'class-variance-authority'
import type { ComponentProps } from 'react'

const badgeVariants = cva(
  'tw:inline-flex tw:shrink-0 tw:items-center tw:rounded-md tw:border tw:border-transparent tw:px-1.5 tw:py-0.5 tw:text-xs tw:font-medium tw:whitespace-nowrap',
  {
    variants: {
      kind: {
        all: 'badge-neutral',
        breaking: 'badge-danger',
        added: 'badge-added',
        changed: 'badge-changed',
        fixed: 'badge-fixed',
        removed: 'badge-removed',
        unclassified: 'badge-neutral',
      },
    },
    defaultVariants: { kind: 'all' },
  },
)

export function Badge({
  kind,
  ...props
}: ComponentProps<'span'> & VariantProps<typeof badgeVariants>) {
  return (
    <span {...props} data-slot="badge" className={badgeVariants({ kind })} />
  )
}

export function Skeleton(props: ComponentProps<'div'>) {
  return (
    <div
      {...props}
      data-slot="skeleton"
      className="compare-skeleton tw:rounded-md"
    />
  )
}
