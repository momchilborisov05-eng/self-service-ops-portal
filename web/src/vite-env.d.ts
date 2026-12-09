// Makes import.meta.env strict: only the variables declared below (and
// Vite's own) exist, so a misspelled name is a type error.
interface ViteTypeOptions {
  strictImportMetaEnv: unknown;
}

interface ImportMetaEnv {
  readonly VITE_AUTH_MODE?: string;
  readonly VITE_OIDC_AUTHORITY?: string;
  readonly VITE_OIDC_CLIENT_ID?: string;
  readonly VITE_OIDC_GROUPS_CLAIM?: string;
}
