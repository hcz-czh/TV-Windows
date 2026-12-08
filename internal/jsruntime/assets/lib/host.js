// The host bridge, injected by the desktop runtime.
//
// Android registers the same object as the virtual module "catvod:host"; the
// desktop runtime installs it on globalThis before the bundle runs, so the
// module only has to hand it over.
const host = globalThis.__host;

if (!host) throw new Error('Host bridge is not installed');

export default host;
