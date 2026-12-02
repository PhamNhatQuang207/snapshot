/// <reference types="vite/client" />

// Login settings, fixed at build time: .env.development locally, SSM parameters on AWS.
interface ImportMetaEnv {
  readonly VITE_AUTH_AUTHORITY: string
  readonly VITE_AUTH_CLIENT_ID: string
  /** Cognito's /logout URL; empty locally (the fake server's discovery document has one). */
  readonly VITE_AUTH_LOGOUT_URL?: string
}

interface ImportMeta {
  readonly env: ImportMetaEnv
}
