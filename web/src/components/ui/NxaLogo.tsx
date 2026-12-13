export function NxaLogo({ className = 'h-8 w-auto' }: { className?: string }) {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 120 48"
      fill="none"
      role="img"
      aria-label="Nexxa nXa"
      className={className}
    >
      <path
        d="M16 36V18M16 25C16 19.5 20 18 25 18C30.5 18 34 21 34 26V36"
        stroke="var(--text-primary, #171B2A)"
        strokeWidth="4.2"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <path
        d="M47 12L73 36M73 12L47 36"
        stroke="var(--accent-solid, #3B52A3)"
        strokeWidth="4.6"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <path
        d="M104 27A9 9 0 1 1 86 27A9 9 0 1 1 104 27M104 18V36"
        stroke="var(--text-primary, #171B2A)"
        strokeWidth="4.2"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}
