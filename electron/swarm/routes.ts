/** The swarms' REST routes (docs/swarm.md); the rules are in core.ts, the doorbell in swarm.ts. */
import type { Application, Request, Response } from 'express';
import { HerdrRpcError } from '../herdr/client';
import { SwarmError, type SwarmService } from './swarm';

function send(res: Response, run: () => unknown | Promise<unknown>): void {
    Promise.resolve()
        .then(run)
        .then(body => res.json(body))
        .catch(err => {
            if (err instanceof SwarmError) return res.status(err.status).json({ error: { code: err.code, message: err.message } });
            if (err instanceof HerdrRpcError)
                return res.status(err.code === 'herdr_unavailable' ? 502 : 400).json({ error: { code: err.code, message: err.message } });
            if (err instanceof SyntaxError) return res.status(400).json({ error: { code: 'bad_json', message: err.message } });
            console.warn('[swarm]', err);
            res.status(500).json({ error: { code: 'internal', message: err instanceof Error ? err.message : String(err) } });
        });
}

const body = (req: Request) => (req.body && typeof req.body === 'object' ? req.body : {}) as Record<string, unknown>;
const query = (req: Request) => req.query as Record<string, unknown>;

export function registerSwarmRoutes(app: Application, swarms: SwarmService): void {
    const route = (method: 'get' | 'post', p: string, handler: (req: Request) => unknown) =>
        app[method](p, (req: Request, res: Response) => send(res, () => handler(req)));
    route('get', '/api/herdr/swarms', () => swarms.list());
    route('get', '/api/herdr/swarm', req => swarms.snapshot(query(req)));
    route('get', '/api/herdr/swarm/read', req => swarms.read(query(req)));
    route('get', '/api/herdr/swarm/status', req => swarms.status(query(req)));
    route('get', '/api/herdr/swarm/wait', req => swarms.wait(query(req)));
    route('post', '/api/herdr/swarm/add', req => swarms.add(body(req)));
    route('post', '/api/herdr/swarm/post', req => swarms.post(body(req)));
    route('post', '/api/herdr/swarm/kill', req => swarms.kill(body(req)));
    route('post', '/api/herdr/swarm/limit', req => swarms.limit(body(req)));
    route('post', '/api/herdr/swarm/prune', req => swarms.prune(body(req)));
    route('post', '/api/herdr/swarm/reset', req => swarms.reset(body(req)));
    route('post', '/api/herdr/swarm/model', req => swarms.model(body(req)));
    route('post', '/api/herdr/swarm/title', req => swarms.title(body(req)));
    route('post', '/api/herdr/swarm/plan', req => swarms.plan(body(req)));
    route('post', '/api/herdr/swarm/channel', req => swarms.channel(body(req)));
    route('post', '/api/herdr/swarm/end', req => swarms.end(body(req)));
}
