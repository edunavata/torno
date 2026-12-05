# Harness SDD (ideas, sin implementar)

Requisito base: genérico y reutilizable para cualquier proyecto; torno es solo un agente/driver más y el primer caso de uso. Objetivo: proyectos eficientes, ordenados y baratos. Se construye tras cerrar el core (H3 + eval). Paso intermedio: `scripts/run-task.sh N slug`.

## Roles y ciclo
- Razonador (Claude/Gemini/Opus) diseña y endurece la spec (firmas, tests con nombre, fuera de alcance) y revisa; ejecutor barato (deepseek-flash vía torno) implementa hasta `make check` verde.
- Bidireccional: el ejecutor pregunta ante ambigüedad en vez de inventar; no siempre termina a la primera.
- Ciclo: pull → rebuild torno si main avanzó → worktree ../torno-tN rama tN-slug (paralelo si paquetes distintos) → `torno -p` → revisión → parche → commit Conventional Commits → rebase → push → CI → close-task.sh.
- Sandbox: .git ro y sin red → git fuera de torno. Protegidos (AGENTS.md) necesitan allow explícito.

## Turnos y coste
- 50 turnos se agotan en internal/agent y parches grandes. `--continue` arrastra todo el contexto (T40: 5M tokens). Mejor: sesión NUEVA "parcialmente hecho, mira git diff, comprueba tests X, completa" (~0,003$). Partir tareas (máx 2 paquetes) y/o max_turns 80-100.
- Principio #1: verificar nunca cuesta más que lo ahorrado. Revisión por riesgo: N0 sin LLM; N1 barato solo diff; N2 fuerte solo agent/estado/concurrencia/permisos. Dato: tarea 0,01–0,07$; revisión Sonnet 0,52$; Gemini gratis equivalente.
- Trazabilidad de coste por commit: trailers `Agent:`, `Model:`, `Cost-USD:`, `Task:` (torno ya emite coste en el JSON).

## Revisión
- Revisor automático por `-p` con agente de tarifa plana (claude -p, codex exec, agy) o modelo barato; plantillas de prompt por riesgo (adversarial para permisos). Gemini web = fallback manual gratis.
- Revisión multi-modelo en puntos de alto riesgo (`review: multi` en la spec): el harness consolida (deduplicar, votar, convertir en tests). Dato T52: modelos con diff pegado encontraron 2-3 cosas; agy y Codex con acceso al repo, 7 y 6 bypasses.
- Meta-loop: cada hallazgo de revisión → test/regla/skill reutilizable.
- Logs como verificación: revisar trazas es un paso del ciclo. Gate que analiza la sesión JSONL (errores de tool, denegaciones, turnos desperdiciados). Caso real: tests verdes, pero el log del eval reveló runner sin permisos y modelo sin poder borrar.

## Flota y enrutado
- Inventario de clientes (Claude Code, Codex, agy, torno+OpenRouter) con adaptadores uniformes `run_task(prompt, worktree, model, budget) → JSON` y tests de contrato por adaptador (los CLIs cambian).
- Usar tarifas planas antes que OpenRouter. Monitor de cuota/créditos (endpoint de saldo OpenRouter; estado local con cooldown tras 429).
- Enrutado determinista por metadatos de la tarea (risk, complexity, preferred_tier, agent, model, status) + disponibilidad; desborde a torno+barato.
- Medir eficiencia por agente y modelo con el mismo eval: acierto, coste, turnos, tokens, tiempo, errores, denegaciones. Falta adaptador eval para claude -p / codex exec.

## Visibilidad y puente
- Plan como grafo de dependencias (paralelismo), estado en vivo, progreso hacia hito (Gantt/burndown).
- Planificar en chat web de tarifa plana y solo dar luz verde; ejecución oculta. Puente sin copiar/pegar (MCP/carpeta + watcher o `ingest`), resumen único al final.
- Orquestador: respuestas cortas, solo lo accionable, comandos listos, spec cerrada, decide en vez de enumerar, no redescubre.

## Antes de diseñar
Estudiar (sin verificar): Claude Squad, Orca, Emdash, Kepler, Nimbalyst, Hermes, "agent harness engineering". Ver qué resuelven y qué no (routing por coste/riesgo, puente desde chat).
