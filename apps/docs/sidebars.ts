import type { SidebarsConfig } from '@docusaurus/plugin-content-docs';

const sidebars: SidebarsConfig = {
  docsSidebar: [
    // Getting started & overview
    {
      type: 'doc',
      id: 'introduction/index',
      label: 'Introduction',
    },
    {
      type: 'doc',
      id: 'getting-started/index',
      label: 'Installation',
    },
    {
      type: 'doc',
      id: 'core-concepts/index',
      label: 'Core Concepts',
    },
    {
      type: 'doc',
      id: 'features/index',
      label: 'Features',
    },
    {
      type: 'doc',
      id: 'examples/index',
      label: 'Examples',
    },

    // Step-by-step guides
    {
      type: 'category',
      label: 'User Guides',
      items: [
        'guides/recording-and-inspecting',
        'guides/replay-and-divergence',
      ],
    },
    {
      type: 'category',
      label: 'Advanced Guides',
      items: [
        'advanced/live-continuation-and-what-if',
        'advanced/corpus-approvals-and-ci',
      ],
    },

    // SDKs, CLI & integrations
    {
      type: 'category',
      label: 'SDKs',
      items: [
        'sdk/index',
        'sdk/go/index',
        'sdk/python/index',
        'sdk/typescript/index',
      ],
    },
    {
      type: 'doc',
      id: 'cli/index',
      label: 'CLI Reference',
    },
    {
      type: 'doc',
      id: 'mcp/index',
      label: 'MCP Integration',
    },
    {
      type: 'doc',
      id: 'adapters/index',
      label: 'Runtime Adapters',
    },

    // Production & internals
    {
      type: 'doc',
      id: 'storage/index',
      label: 'Storage & Performance',
    },
    {
      type: 'doc',
      id: 'security/index',
      label: 'Security',
    },
    {
      type: 'doc',
      id: 'specification/index',
      label: 'Bundle Specification',
    },

    // Help & community
    {
      type: 'doc',
      id: 'troubleshooting/index',
      label: 'Troubleshooting',
    },
    {
      type: 'doc',
      id: 'contributing/index',
      label: 'Contributing',
    },
  ],
};

export default sidebars;
