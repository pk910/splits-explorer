import React from 'react'

export default function CustomGasIcon({ ...props }): JSX.Element {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      width="12"
      height="12"
      viewBox="0 0 12 12"
      fill="none"
      {...props}
    >
      <g clipPath="url(#clip0_620_863)">
        <path
          d="M1.5 11H7.5"
          stroke="#3B82F6"
          strokeWidth="1.33333"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
        <path
          d="M2 4.5H7"
          stroke="#3B82F6"
          strokeWidth="1.33333"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
        <path
          d="M7 11V2C7 1.73478 6.89464 1.48043 6.70711 1.29289C6.51957 1.10536 6.26522 1 6 1H3C2.73478 1 2.48043 1.10536 2.29289 1.29289C2.10536 1.48043 2 1.73478 2 2V11"
          stroke="#3B82F6"
          strokeWidth="1.33333"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
        <path
          d="M7 6.5H8C8.26522 6.5 8.51957 6.60536 8.70711 6.79289C8.89464 6.98043 9 7.23478 9 7.5V8.5C9 8.76522 9.10536 9.01957 9.29289 9.20711C9.48043 9.39464 9.73478 9.5 10 9.5C10.2652 9.5 10.5196 9.39464 10.7071 9.20711C10.8946 9.01957 11 8.76522 11 8.5V4.915C11.0001 4.78304 10.9741 4.65237 10.9235 4.53052C10.8728 4.40866 10.7986 4.29803 10.705 4.205L9 2.5"
          stroke="#3B82F6"
          strokeWidth="1.33333"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </g>
      <defs>
        <clipPath id="clip0_620_863">
          <rect width="12" height="12" fill="white" />
        </clipPath>
      </defs>
    </svg>
  )
}
