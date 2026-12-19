import type { Config } from "tailwindcss";

const config: Config = {
  darkMode: "class",
  content: ["./src/**/*.{astro,html,js,jsx,ts,tsx}"],
  theme: {
    extend: {
      colors: {
        aide: {
          bg: "var(--bg)",
          surface: "var(--surface)",
          "surface-hover": "#393029",
          border: "var(--line)",
          "border-light": "#605348",
          text: "var(--ink)",
          "text-muted": "var(--muted)",
          "text-dim": "#b4a596",
          accent: "var(--accent)",
          "accent-dark": "#ff9663",
          "accent-light": "#ffc298",
          "accent-dim": "#aa572c",
          green: "#34d399",
          red: "#f87171",
          yellow: "#fbbf24",
        },
      },
      fontFamily: {
        mono: [
          "Red Hat Mono",
          "Fira Code",
          "Consolas",
          "monospace",
        ],
        sans: ["Source Sans 3", "system-ui", "sans-serif"],
      },
      fontSize: {
        xs: ["0.78rem", { lineHeight: "1rem" }],
        sm: ["0.8rem", { lineHeight: "1.25rem" }],
        base: ["0.94rem", { lineHeight: "1.4" }],
      },
      borderRadius: {
        DEFAULT: "0.5rem",
        sm: "0.375rem",
      },
    },
  },
  plugins: [],
};

export default config;
