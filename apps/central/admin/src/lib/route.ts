import type { paths } from '@authway/contract/schema'

export type Method = 'get' | 'post' | 'put' | 'patch' | 'delete'

/** The paths of the contract that answer the method. */
export type PathsWith<M extends Method> = { [P in keyof paths]: paths[P] extends Record<M, unknown> ? P : never }[keyof paths]

/** The names between braces in a path of the contract: `/clients/{id}` has `id`. */
export type ParamNames<P extends string> = P extends `${string}{${infer Name}}${infer Rest}` ? Name | ParamNames<Rest> : never

/**
 * The address of a call, from a path the contract has for that method. A path it does not have — a typo, a
 * route that was renamed — does not compile, and neither does a call that leaves out a parameter the path
 * names or gives one it does not. The result is the string the HTTP client takes.
 */
export function route<M extends Method, P extends PathsWith<M> & string>(
  _method: M,
  path: P,
  ...params: [ParamNames<P>] extends [never] ? [] : [Record<ParamNames<P>, string>]
): string {
  const values = (params[0] ?? {}) as Record<string, string>
  return path.replace(/\{([^}]+)\}/g, (_, name: string) => encodeURIComponent(values[name]))
}

/** The contract's description of one call. */
type Operation<M extends Method, P extends PathsWith<M>> = paths[P][M]

type JsonOf<C> = C extends { content: { 'application/json': infer B } } ? B : void

/** What a call answers when it succeeds: the body of its 200 or 201, nothing for a 204. */
type Success<R> = R extends { 200: infer C } ? JsonOf<C> : R extends { 201: infer C } ? JsonOf<C> : R extends { 204: unknown } ? void : never

/** The body a call answers with, as the contract has it. */
export type Answer<M extends Method, P extends PathsWith<M>> = Operation<M, P> extends { responses: infer R } ? Success<R> : never

/** The JSON body the contract takes for a call; never when it takes none. */
export type RequestBody<M extends Method, P extends PathsWith<M>> =
  Operation<M, P> extends { requestBody?: infer B } ? JsonOf<NonNullable<B>> : never

/** The query parameters the contract names for a call; never when it names none. */
export type Query<M extends Method, P extends PathsWith<M>> =
  Operation<M, P> extends { parameters: { query?: infer Q } } ? NonNullable<Q> : never

type PathPart<P extends string> = [ParamNames<P>] extends [never] ? { path?: never } : { path: Record<ParamNames<P>, string> }
type QueryPart<M extends Method, P extends PathsWith<M>> = [Query<M, P>] extends [never] ? { query?: never } : { query?: Query<M, P> }
type BodyPart<M extends Method, P extends PathsWith<M>> = [RequestBody<M, P>] extends [never]
  ? { body?: never }
  : Operation<M, P> extends { requestBody: unknown }
    ? { body: RequestBody<M, P> }
    : { body?: RequestBody<M, P> }

/**
 * What a call to that path takes besides its address: the names its path has, its query parameters and its
 * body — each only when the contract has it, and required when the contract requires it.
 */
export type CallOptions<M extends Method, P extends PathsWith<M> & string> = PathPart<P> & QueryPart<M, P> & BodyPart<M, P> & { tenant?: string }
