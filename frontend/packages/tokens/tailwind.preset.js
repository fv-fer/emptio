/** Shared preset for web (Tailwind v4 @config) and NativeWind v4. */
module.exports = {
  theme: {
    extend: {
      colors: {
        bg: "var(--bg)",
        surface: "var(--surface)",
        fg: "var(--fg)",
        muted: "var(--muted)",
        border: "var(--border)",
        accent: { DEFAULT: "var(--accent)", strong: "var(--accent-strong)" },
        sun: { DEFAULT: "var(--sun)", deep: "var(--sun-deep)" },
        success: "var(--success)",
        danger: "var(--danger)",
      },
      fontFamily: {
        display: ["Bricolage Grotesque", "Inter", "system-ui", "sans-serif"],
        body: ["Inter", "system-ui", "sans-serif"],
        mono: ["JetBrains Mono", "ui-monospace", "monospace"],
      },
      borderRadius: { DEFAULT: "12px", lg: "18px" },
    },
  },
};
