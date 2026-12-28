/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{ts,tsx}'],
  theme: {
    extend: {
      colors: {
        ink: '#172235',
        muted: '#68758a',
        subtle: '#8c99ab',
        line: '#dfe5ed',
        canvas: '#f5f7fa',
        navy: { DEFAULT: '#101c2e', 700: '#18273d', 600: '#213957', 500: '#2b4566' },
        brand: { 50: '#eaf0ff', 100: '#dbe7ff', 500: '#326bea', 600: '#285dcc', 700: '#1e4bb0' },
        teal: { 50: '#e5f5f1', 100: '#c9ebe2', 600: '#138474', 700: '#176f61' },
        amber: { 50: '#fff3dd', 100: '#fde5bd', 600: '#a86408' },
        danger: { 50: '#ffeded', 100: '#ffd7d7', 600: '#c34848', 700: '#a63434' },
      },
      fontFamily: {
        sans: ['Inter', '"PingFang SC"', '"Microsoft YaHei"', 'system-ui', 'sans-serif'],
        mono: ['"SFMono-Regular"', 'Consolas', '"Liberation Mono"', 'monospace'],
      },
      boxShadow: {
        dialog: '0 24px 60px rgba(16, 28, 46, 0.22)',
      },
    },
  },
  plugins: [],
}
