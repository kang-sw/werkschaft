import type { GroundAdapter, GroundAdapterFactory } from './types.ts';
import { createMeadowGround } from './ground-meadow.ts';
import { createNeutralGround } from './ground-neutral.ts';

export interface GroundRegistry {
  register(id: string, factory: GroundAdapterFactory): void;
  has(id: string): boolean;
  list(): readonly string[];
  create(id: string, gl: WebGL2RenderingContext): GroundAdapter;
}

export function createGroundRegistry(initial: Readonly<Record<string, GroundAdapterFactory>> = {}): GroundRegistry {
  const factories = new Map<string, GroundAdapterFactory>();
  const registry: GroundRegistry = {
    register(id, factory) {
      if (typeof id !== 'string' || !/^[a-z][a-z0-9-]*$/.test(id)) {
        throw new Error('Invalid ground id: expected a lowercase letter followed by lowercase letters, digits or hyphens');
      }
      if (factories.has(id)) throw new Error(`Ground id already registered: ${id}`);
      factories.set(id, factory);
    },
    has: id => factories.has(id),
    list: () => Object.freeze([...factories.keys()]),
    create(id, gl) {
      const factory = factories.get(id);
      if (!factory) throw new Error(`Unknown ground id: ${id}`);
      return factory(gl);
    },
  };
  for (const [id, factory] of Object.entries(initial)) registry.register(id, factory);
  return registry;
}

export const DEFAULT_GROUND_ID = 'meadow';
export function createDefaultGroundRegistry(): GroundRegistry {
  return createGroundRegistry({ meadow: createMeadowGround, neutral: createNeutralGround });
}
export const defaultGroundRegistry = createDefaultGroundRegistry();
