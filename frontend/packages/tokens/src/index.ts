export const tokens = {
  color: {
    bg: "oklch(0.982 0.008 245)",
    surface: "oklch(1 0 0)",
    fg: "oklch(0.24 0.03 260)",
    muted: "oklch(0.50 0.02 255)",
    border: "oklch(0.912 0.01 255)",
    accent: "oklch(0.55 0.16 252)",
    accentStrong: "oklch(0.47 0.17 253)",
    sun: "oklch(0.88 0.13 95)",
    sunDeep: "oklch(0.47 0.12 72)",
    success: "oklch(0.54 0.13 152)",
    danger: "oklch(0.52 0.19 27)",
    sky: "oklch(0.82 0.075 230)",
  },
  font: {
    display: "'Bricolage Grotesque', 'Inter', system-ui, sans-serif",
    body: "'Inter', -apple-system, 'Segoe UI', system-ui, sans-serif",
    mono: "'JetBrains Mono', ui-monospace, 'SF Mono', Menlo, monospace",
  },
  radius: { md: 12, lg: 18 },
} as const;

export type Tokens = typeof tokens;
