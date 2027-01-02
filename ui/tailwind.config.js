module.exports = {
  content: [ 
    './src/**/*.html',
    './src/**/*.{js,jsx,ts,tsx}' 
  ],
  darkMode: 'media', // or 'media' or 'class'
  theme: {
    extend: {
      colors: {
        livereview: {
          DEFAULT: '#181C24', // dark background
          accent: '#3B82F6', // blue accent (buttons, headings)
          purple: '#7C3AED', // purple accent (cards, highlights)
          green: '#22C55E', // green accent (success, highlights)
          cardPurple: '#7C3AED',
          cardBlue: '#2563EB',
          cardGreen: '#16A34A',
          cardText: '#F3F4F6',
        },
        background: '#181C24',
        accent: '#3B82F6',
        purple: '#7C3AED',
        green: '#22C55E',
        cardPurple: '#7C3AED',
        cardBlue: '#2563EB',
        cardGreen: '#16A34A',
        cardText: '#F3F4F6',
      },
      keyframes: {
        mcpLogoSlidePop: {
          '0%': { opacity: '0', transform: 'translateX(-10px) scale(0.6)' },
          '70%': { opacity: '1', transform: 'translateX(1.5px) scale(1.14)' },
          '100%': { opacity: '1', transform: 'translateX(0) scale(1)' },
        },
        mcpLogoWave: {
          '0%, 84%, 100%': { transform: 'translateY(0) scale(1)' },
          '90%': { transform: 'translateY(-2.5px) scale(1.18)' },
          '95%': { transform: 'translateY(0) scale(1)' },
        },
      },
      animation: {
        'mcp-logo':
          'mcpLogoSlidePop 0.52s cubic-bezier(0.34, 1.56, 0.64, 1) both, mcpLogoWave 5.4s cubic-bezier(0.34, 1.56, 0.64, 1) infinite',
      },
    },
  },
  variants: {
    extend: {},
  },
  plugins: [],
}
