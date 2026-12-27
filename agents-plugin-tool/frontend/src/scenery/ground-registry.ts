import { runInitAsync } from './init-tasks.ts';
import type { InitTasks } from './init-tasks.ts';
import type { GroundAdapter, GroundAdapterFactory } from './types.ts';
import { createNeutralGround } from './ground-neutral.ts';
import { createGranadaGround } from './ground-granada.ts';
import { createNamsanGround } from './ground-namsan.ts';
import { createGwangalliGround } from './ground-gwangalli.ts';
import { createAlhambraGround } from './ground-alhambra.ts';
import { createThawGround } from './ground-thaw.ts';
import { createAlpsGround } from './ground-alps.ts';
import { createPastureGround, createPastureGroundAsync } from './ground-pasture.ts';
import { createGyeonghoeruGround } from './ground-gyeonghoeru.ts';

export type AsyncGroundAdapterFactory = (gl: WebGL2RenderingContext, tasks: InitTasks) => Promise<GroundAdapter>;

export interface GroundRegistry {
  register(id: string, factory: GroundAdapterFactory, createAsync?: AsyncGroundAdapterFactory): void;
  has(id: string): boolean;
  list(): readonly string[];
  create(id: string, gl: WebGL2RenderingContext): GroundAdapter;
  createAsync?(id: string, gl: WebGL2RenderingContext, tasks: InitTasks): Promise<GroundAdapter>;
}

export function createGroundRegistry(initial: Readonly<Record<string, GroundAdapterFactory>> = {}): GroundRegistry {
  const asyncFactories = new Map<string, AsyncGroundAdapterFactory>();
  const factories = new Map<string, GroundAdapterFactory>();
  const registry: GroundRegistry = {
    register(id, factory, createAsync) {
      if (typeof id !== 'string' || !/^[a-z][a-z0-9-]*$/.test(id)) {
        throw new Error('Invalid ground id: expected a lowercase letter followed by lowercase letters, digits or hyphens');
      }
      if (factories.has(id)) throw new Error(`Ground id already registered: ${id}`);
      factories.set(id, factory);
      if (createAsync) asyncFactories.set(id, createAsync);
    },
    createAsync(id, gl, tasks) {
      const asyncFactory = asyncFactories.get(id);
      if (asyncFactory) return asyncFactory(gl, tasks);
      return runInitAsync((function* () { return registry.create(id, gl); })(), tasks);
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

export const DEFAULT_GROUND_ID = 'pasture';
/** An id the registry does not hold shows the default ground. When the default is missing too, the requested id stays and `create` rejects it. */
export function resolveGroundId(registry: GroundRegistry, requested: string = DEFAULT_GROUND_ID): string {
  return registry.has(requested) || !registry.has(DEFAULT_GROUND_ID) ? requested : DEFAULT_GROUND_ID;
}
export function createDefaultGroundRegistry(): GroundRegistry {
  const registry = createGroundRegistry();
  registry.register('neutral', createNeutralGround);
  registry.register('pasture', createPastureGround, createPastureGroundAsync);
  registry.register('gyeonghoeru', gl => createGyeonghoeruGround(gl));
  registry.register('alps', createAlpsGround);
  registry.register('thaw', createThawGround);
  registry.register('granada', createGranadaGround);
  registry.register('namsan', createNamsanGround);
  registry.register('alhambra', createAlhambraGround);
  registry.register('gwangalli', createGwangalliGround);
  return registry;
}
export const defaultGroundRegistry = createDefaultGroundRegistry();
