# CLAUDE.md

Guía para trabajar en este repo con Claude.

## Qué es

App de escritorio que recorre por voz un spec de un PR de GitHub, párrafo por párrafo, explica qué afirma y por qué, y se deja interrumpir ("¿por qué?", "dame un ejemplo") para profundizar sobre la frase que estaba sonando.

## Fuente de requerimientos

- `docs/inception.md` es la fuente de verdad del alcance. Leelo antes de implementar algo nuevo.
- Los requisitos tienen IDs (`RF-xx`, `RNF-xx`). Cada issue y cada PR referencia los IDs que cubre.
- Si una tarea contradice el inception o necesita algo que no está ahí, no lo resuelvas en el código: proponé el cambio en un PR sobre `docs/inception.md` o dejalo como pregunta en el issue.
- No agregues funcionalidad fuera de la fase en curso (ver §14 del inception).

## Stack

| Capa | Tecnología |
| --- | --- |
| UI y audio | Electron (renderer): `getUserMedia` con cancelación de eco, VAD, reproducción |
| Backend | Go, proceso hijo de Electron |
| STT | whisper.cpp vía bindings de Go |
| TTS | Motor local, a definir (debe dar marcas de tiempo por palabra) |
| LLM | API en la nube, detrás de un puerto |
| Persistencia | SQLite + índice vectorial en disco |
| Comunicación | WebSocket en localhost con token por arranque |

## Estructura prevista

```
app/        Electron: main, preload y renderer (UI + audio)
backend/    Go
  cmd/      binario del backend
  internal/
    core/      dominio y orquestador (máquina de estados, cursor, pila)
    ports/     interfaces: STT, TTS, LLM, SpecSource, Store
    adapters/  whispercpp, llm, github, localfile, sqlite, tts
docs/       inception y decisiones
```

Cuando el scaffolding exista, actualizá esta sección y agregá los comandos de build, test y lint.

## Reglas de arquitectura

- **Hexagonal.** `core` no importa adaptadores ni SDKs de proveedores; solo depende de `ports`. Cada proveedor (whisper.cpp, LLM, GitHub, SQLite, TTS) es un adaptador.
- **Fakes para tests.** Cada puerto tiene un fake en memoria. Los tests del orquestador no tocan red, audio ni modelos.
- **Cancelación.** Toda generación en curso (LLM, TTS) recibe un `context.Context`. El barge-in cancela ese contexto; nada debe seguir hablando ni generando después.
- **El corte de audio es local.** El VAD y el mute del TTS viven en Electron y no esperan al backend (RNF-01: ≤ 250 ms p95).
- **La voz solo controla el recorrido del spec.** Elegir proyecto, PR, spec o modo es UI manual; no agregues intents de voz para eso.
- **Fidelidad.** Toda razón que el sistema diga lleva origen (`spec`, `deduccion`, `pr`, `inferencia`). Una cita a `spec` o `pr` que no se verifica se degrada a `inferencia`. No relajes esta regla para que una explicación "suene mejor".

## Go

- Errores con contexto (`fmt.Errorf("...: %w", err)`); nada de `panic` fuera de `main`.
- Goroutines siempre atadas a un `context.Context` y con dueño claro de su cierre.
- Tests de tabla; `go test -race` para todo lo que toque el orquestador.
- Sin estado global; dependencias por constructor.

## Electron

- `contextIsolation` activado y `nodeIntegration` desactivado en el renderer; exponer solo lo necesario por `preload`.
- El renderer no habla con GitHub ni con el LLM: todo pasa por el backend.

## Seguridad y privacidad

- Nunca loguear tokens, contenido de specs ni transcripciones completas.
- El token de GitHub va al llavero del sistema operativo, no a archivos ni variables de entorno persistidas.
- Acceso a GitHub de solo lectura.

## Idioma

- Docs, issues y PRs en español.
- Código, identificadores y mensajes de log en inglés.
- Commits en español, con prefijo de tipo (`feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`).

## Flujo de trabajo

1. Tomar un issue; confirmar qué `RF`/`RNF` cubre.
2. Rama `tipo/descripcion-corta` (por ejemplo `feat/barge-in`).
3. PR que referencie el issue (`Closes #n`) y los IDs del inception.
4. Si cambia el alcance, el mismo PR (o uno previo) actualiza `docs/inception.md`.
