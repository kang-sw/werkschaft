/// <reference path="../../lib/companion-state-machine/worker-source.d.ts" />
// Text of the bundled worker. Only the build knows this kind of import, so
// client.ts loads the module on demand and Node tests never reach it.
import source from 'worker-source:./worker-main.ts';

export default source;
