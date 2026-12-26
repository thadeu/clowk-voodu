import defaultMdxComponents from 'fumadocs-ui/mdx';
import type { MDXComponents } from 'mdx/types';

import TrafficShot from './TrafficShot';

export function getMDXComponents(components?: MDXComponents) {
  return {
    ...defaultMdxComponents,
    TrafficShot,
    ...components,
  } satisfies MDXComponents;
}
