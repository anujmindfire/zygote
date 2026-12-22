import { themes as prismThemes } from 'prism-react-renderer';
import type { Config } from '@docusaurus/types';
import type * as Preset from '@docusaurus/preset-classic';

const SITE_OWNER =
  process.env.DOCS_SITE_OWNER ||
  process.env.GITHUB_REPOSITORY_OWNER ||
  'mindfiredigital';
const REPO_OWNER = process.env.DOCS_REPO_OWNER || 'mindfiredigital';
const REPO = process.env.DOCS_REPO_NAME || 'zygote';
const SITE_URL = process.env.DOCS_SITE_URL || `https://${SITE_OWNER}.github.io`;
const BASE_URL = process.env.DOCS_BASE_URL || `/${REPO}/`;
const REPO_URL = `https://github.com/${REPO_OWNER}/${REPO}`;

const config: Config = {
  title: 'Zygote',
  tagline: 'A flight recorder for AI agent runs',
  favicon: 'img/zygote-logo.png',
  url: SITE_URL,
  baseUrl: BASE_URL,
  organizationName: SITE_OWNER,
  projectName: REPO,
  trailingSlash: false,
  onBrokenLinks: 'throw',
  future: {
    v4: true,
  },
  i18n: {
    defaultLocale: 'en',
    locales: ['en'],
  },
  markdown: {
    mermaid: true,
    hooks: {
      onBrokenMarkdownLinks: 'throw',
    },
  },
  themes: ['@docusaurus/theme-mermaid'],
  presets: [
    [
      'classic',
      {
        docs: {
          sidebarPath: './sidebars.ts',
          showLastUpdateTime: false,
        },
        blog: false,
        sitemap: {
          lastmod: 'date',
          changefreq: 'weekly',
          priority: 0.5,
        },
        theme: {
          customCss: './src/css/custom.css',
        },
      } satisfies Preset.Options,
    ],
  ],
  themeConfig: {
    metadata: [
      {
        name: 'description',
        content:
          'Zygote — A flight recorder for AI agent runs. Record, replay, verify, and debug AI agent execution with content-addressed snapshots and deterministic effect replay.',
      },
      {
        name: 'keywords',
        content:
          'zygote, ai agents, flight recorder, deterministic replay, merkle tree, blake3, mcp, regression testing',
      },
    ],
    colorMode: {
      defaultMode: 'dark',
      disableSwitch: false,
      respectPrefersColorScheme: false,
    },
    navbar: {
      title: 'Zygote',
      logo: {
        alt: 'Zygote Logo',
        src: 'img/zygote-logo.png',
      },
      items: [
        {
          type: 'docSidebar',
          sidebarId: 'docsSidebar',
          position: 'left',
          label: 'Documentation',
        },
        {
          href: REPO_URL,
          position: 'right',
          className: 'header-github-link',
          'aria-label': 'GitHub repository',
        },
      ],
    },
    footer: {
      style: 'dark',
      copyright: `© ${new Date().getFullYear()} Mindfire FOSS`,
    },
    prism: {
      theme: prismThemes.github,
      darkTheme: prismThemes.dracula,
      additionalLanguages: [
        'go',
        'python',
        'typescript',
        'javascript',
        'bash',
        'json',
        'yaml',
        'toml',
        'docker',
      ],
    },
    mermaid: {
      theme: { light: 'neutral', dark: 'dark' },
    },
  } satisfies Preset.ThemeConfig,
};

export default config;
