# Zygote Documentation (`apps/docs`)

Docusaurus v3 documentation website for [Zygote](https://github.com/mindfiredigital/zygote), published at [https://mindfiredigital.github.io/zygote/](https://mindfiredigital.github.io/zygote/).

## Commands

Run all commands from `apps/docs/`:

```bash
npm ci
npm run start       # Local development server with hot reload
npm run typecheck   # TypeScript type checking
npm run build       # Production static build (outputs to apps/docs/build/)
npm run serve       # Serve the production build locally
```

## Configuration

Repository organization and GitHub Pages settings are defined at the top of `docusaurus.config.ts` (`SITE_OWNER`, `REPO_OWNER`, and `REPO`, defaulting to `mindfiredigital` / `zygote`).
