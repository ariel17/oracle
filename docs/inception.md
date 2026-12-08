# Inception: Lector conversacional de specs por voz

> Estado: borrador para discusión · Fecha: 2026-12-08 · Autor: @ariel17
>
> Este documento es la fuente de requerimientos del proyecto. Los issues referencian sus IDs (`RF-xx`, `RNF-xx`). Los cambios de alcance se hacen por PR sobre este archivo.

## 1. Problema

Leer un spec es lento y pasivo. Las decisiones aparecen como afirmaciones y el razonamiento queda implícito o repartido en otras secciones. En un review de PR esto se multiplica: hay que reconstruir por qué se decidió cada cosa, muchas veces a partir de la discusión del PR.

## 2. Visión

Una app de escritorio que recorre por voz un spec de un PR de GitHub, párrafo por párrafo. Por cada uno explica qué afirma, cómo se llega a esa conclusión y qué supone. El usuario la interrumpe en cualquier momento ("¿por qué?", "dame un ejemplo", "más simple") y la explicación se extiende sobre la frase que estaba sonando.

**Principio rector: fidelidad antes que fluidez.** Muchas veces el spec no dice por qué decidió algo. El sistema siempre distingue en voz alta entre lo que dice el spec, lo que se deduce de otras secciones y lo que es inferencia propia.

## 3. Objetivos y no-objetivos

### Objetivos

1. Entender un spec de 10 a 30 páginas sin mirar la pantalla, con auriculares.
2. Explicar cada párrafo en 20 a 45 segundos: qué afirma, por qué y qué supone.
3. Cortar el audio en menos de 250 ms cuando el usuario habla y retomar desde la frase interrumpida.
4. Profundizar por niveles: cada "¿por qué?" baja un nivel sobre el mismo punto; "seguí" vuelve al recorrido.
5. Marcar siempre el origen de cada razón: spec, otra sección, comentario del PR o inferencia.
6. Dejar al final un resumen de la sesión con dudas y notas, listo para pegar como comentario de review.

### No-objetivos

- Editar el spec o publicar comentarios en el PR (el resumen se copia a mano).
- Sesiones multiusuario o revisión en equipo.
- Escribir specs nuevos.
- Funcionar sin conexión: GitHub y el LLM requieren red.
- Control por voz fuera del recorrido del spec (ver §4.1).

## 4. Experiencia de usuario

### 4.1 Principio de interacción

**La voz controla solo el recorrido del spec.** Elegir proyecto, PR, spec y modo, exportar el resumen o retomar una sesión se hace a mano en la interfaz.

### 4.2 Flujo de una sesión

1. **Proyecto.** La app abre en el selector de proyectos. Un proyecto es un repo de GitHub que el usuario agrega una vez (owner/repo y, opcionalmente, las rutas donde viven los specs). Propone el último usado.
2. **PR.** Lista de PRs abiertos del proyecto (ver §6.2). El usuario elige uno.
3. **Spec.** Si el PR cambia más de un spec, el usuario elige cuál. Elige además el modo: *documento completo* o *solo cambios*.
4. **Recorrido.** Por cada párrafo: lo lee o lo parafrasea, lo explica y hace una pausa de 1,5 s, que es la ventana natural para preguntar.
5. **Cierre.** Al terminar o al pedirlo, genera un resumen escrito con decisiones clave, preguntas del usuario y notas.

Abrir un Markdown o PDF local queda como opción secundaria del menú.

### 4.3 Modos de lectura

| Modo | Qué hace | Cuándo |
| --- | --- | --- |
| Solo explicar (por defecto) | Parafrasea y explica sin leer el texto | Ataca el tedio |
| Leer y explicar | Lee textual y después explica | Specs cortos o críticos |
| Vistazo | Una o dos frases por párrafo, sin justificación | Primer recorrido |
| Solo cambios | Recorre solo párrafos nuevos o modificados del PR | Segunda vuelta de review |

### 4.4 Comandos de voz

Se entienden en lenguaje natural. Todos actúan sobre el spec en curso.

| Intent | Ejemplos | Qué hace |
| --- | --- | --- |
| `por_que` | "¿por qué?", "¿de dónde sale eso?" | Baja un nivel de profundidad sobre la frase interrumpida |
| `ejemplo` | "dame un ejemplo" | Da un caso concreto del punto actual |
| `simplificar` | "más simple", "no entendí" | Reformula con menos jerga |
| `alternativas` | "¿qué otras opciones había?" | Alternativas y por qué se descartaron, si el spec lo dice |
| `pregunta_libre` | cualquier otra pregunta sobre el contenido | Responde usando el spec como contexto |
| `seguir` | "seguí", "dale" | Vuelve al recorrido donde quedó |
| `repetir` | "repetí", "¿cómo?" | Repite la última frase o explicación |
| `navegar` | "volvé al anterior", "saltá a seguridad" | Mueve el cursor dentro del spec |
| `nota` | "anotá que esto hay que charlarlo" | Guarda una nota atada al párrafo |
| `pausa` | "pará", "esperá" | Pausa sin perder la posición |
| `ruido` | "ajá", tos, charla de fondo | No interrumpe; retoma enseguida |

### 4.5 Ejemplo

> **Sistema:** Este párrafo decide que los eventos se procesan con entrega al-menos-una-vez y consumidores idempotentes. El spec lo justifica en la sección 3: perder un pago es peor que procesarlo dos…
>
> **Usuario:** ¿Por qué no exactamente-una-vez?
>
> **Sistema:** El spec no lo discute. Una razón probable es que exactamente-una-vez entre servicios exige transacciones distribuidas o un broker que lo garantice, y eso suma latencia y acoplamiento. ¿Sigo con el párrafo?
>
> **Usuario:** Dale.
>
> **Sistema:** …procesarlo dos veces, siempre que el consumidor detecte duplicados por el id del evento.

## 5. Requisitos funcionales

| ID | Requisito | Fase |
| --- | --- | --- |
| RF-01 | Ingerir specs desde un PR de GitHub y archivos Markdown y PDF locales | MVP |
| RF-02 | Segmentar en secciones y párrafos; tratar tablas, listas y bloques de código como unidades | MVP |
| RF-03 | Leer o parafrasear cada párrafo y explicarlo según el modo elegido | MVP |
| RF-04 | Detectar la voz del usuario mientras habla el sistema y cortar el audio (barge-in) | MVP |
| RF-05 | Clasificar lo que dijo el usuario en un intent; ignorar ruido y muletillas | MVP |
| RF-06 | Anclar cada pregunta a la frase que se estaba diciendo al interrumpir | MVP |
| RF-07 | Profundizar por niveles con una pila: cada "¿por qué?" apila, "seguí" vacía la pila y retoma | MVP |
| RF-08 | Etiquetar cada razón con su origen: spec (con sección), deducción entre secciones, comentario del PR o inferencia | MVP |
| RF-09 | Navegar por voz dentro del spec: anterior, siguiente, ir a sección, repetir | MVP |
| RF-10 | Convertir contenido no hablable: describir tablas, resumir código, expandir siglas la primera vez | MVP |
| RF-11 | Autenticarse en GitHub (device flow o token) y acceder a repos privados | MVP |
| RF-12 | Configurar proyectos (repos) y listar sus PRs abiertos, marcando los que tocan specs y los que piden review al usuario | MVP |
| RF-13 | Listar los specs que cambia un PR y dejar elegir cuál recorrer | MVP |
| RF-14 | Modo solo cambios: recorrer los párrafos nuevos o modificados entre base y head | MVP |
| RF-15 | Pre-generar la explicación del párrafo siguiente mientras suena el actual | Fase 2 |
| RF-16 | Guardar notas por voz atadas al párrafo | Fase 2 |
| RF-17 | Exportar un resumen de sesión listo para pegar como comentario de review | Fase 2 |
| RF-18 | Retomar una sesión otro día; si el PR cambió, ofrecer recorrer solo lo nuevo | Fase 2 |
| RF-19 | Usar los comentarios de review del PR como evidencia del "por qué" | Fase 2 |
| RF-20 | Atajos de teclado para todo lo que no es el recorrido | Fase 2 |
| RF-21 | Ajustar el nivel técnico al usuario ("soy backend, no expliques qué es una cola") | Fase 2 |
| RF-22 | Consultar otras fuentes (ADRs, tickets, código del repo) para justificar con evidencia real | Fase 3 |
| RF-23 | Señalar huecos: decisiones sin justificación, contradicciones entre secciones | Fase 3 |

## 6. Integración con GitHub

### 6.1 Qué lee

| Dato | Para qué | API |
| --- | --- | --- |
| PRs abiertos del proyecto, con archivos y reviews pedidas | Lista de PRs | GraphQL `repository.pullRequests(states: OPEN)` con `files` y `reviewRequests` |
| Archivos cambiados en el PR | Detectar specs (`.md`, `.mdx`, `.adoc`, `.rst`, rutas configurables) | `GET /repos/{owner}/{repo}/pulls/{n}/files` |
| Contenido en el SHA de head | Texto a recorrer | `GET /repos/{owner}/{repo}/contents/{path}?ref={head_sha}` |
| Contenido en el SHA de base | Modo solo cambios | Mismo endpoint con `ref={base_sha}` |
| Título y descripción del PR | Contexto para las explicaciones | `GET /repos/{owner}/{repo}/pulls/{n}` |
| Comentarios de review y conversación | Evidencia del "por qué" (fase 2) | `GET .../pulls/{n}/comments`, `GET .../issues/{n}/comments` |

### 6.2 Lista de PRs abiertos

Cada fila muestra número, título, autor, última actualización, si es borrador, si pide review al usuario, los specs que toca (con líneas agregadas y quitadas) y, si ya hay sesión, el avance y si el PR cambió desde entonces. Por defecto muestra solo PRs que tocan specs, con los que piden review al usuario arriba. Filtros: todos, solo mi review, por etiqueta. Se refresca al abrir, a mano o cada 5 minutos con la ventana visible. Se maneja con mouse y teclado.

### 6.3 Modo solo cambios

Compara base y head a nivel de párrafo, no de línea. Recorre solo párrafos nuevos o modificados y, en cada modificado, dice primero qué cambió. Los párrafos sin cambios quedan como contexto.

### 6.4 Comentarios del review como evidencia (fase 2)

Los comentarios anclados a líneas del spec se mapean a segmentos. Si discuten una decisión, la razón se cita con origen `pr`: "en el review preguntaron por qué no Kafka, y el autor respondió que…".

### 6.5 Autenticación

- Device flow de OAuth de GitHub (no necesita servidor propio) o token fine-grained con lectura de *Contents* y *Pull requests*.
- Si `gh` está autenticado, ofrecer reutilizar esa sesión.
- Token en el llavero del sistema operativo.
- GitHub Enterprise Server con URL base configurable.

## 7. Arquitectura

### 7.1 Decisiones

| Decisión | Elección | Por qué |
| --- | --- | --- |
| Plataforma | App de escritorio local | El barge-in no depende de la red; specs internos quedan en disco; sin servidor que operar |
| Shell y audio | Electron | Trae Chromium con la misma cancelación de eco en todos los sistemas operativos. Los webviews del sistema (Tauri, Wails) tienen errores conocidos con micrófono y reproducción simultáneos |
| Backend | Go, como proceso hijo de Electron | El orquestador es concurrencia: varios streams y cancelaciones constantes |
| STT | whisper.cpp vía bindings de Go | Local, sin depender de servicios externos |
| TTS | Motor local a definir | Debe entregar marcas de tiempo por palabra |
| LLM | API en la nube, detrás de un puerto | Calidad del razonamiento; proveedor intercambiable |
| Pipeline | En cascada (STT → LLM → TTS), no voz a voz | Lectura exacta, anclaje por palabra y verificación del origen de cada razón antes de hablar |
| Persistencia | SQLite + índice vectorial en disco | Local, sin infraestructura |

### 7.2 Componentes

```mermaid
flowchart LR
  subgraph Electron["Electron: audio y UI"]
    MIC["Micrófono + AEC"] --> VAD["VAD local<br/>corta audio < 250 ms"]
    VAD --> PLAY["Reproductor<br/>reporta posición"]
  end
  subgraph Go["Backend en Go"]
    ORQ["Orquestador<br/>máquina de estados<br/>cursor + pila de niveles<br/>prefetch"]
    STT["STT<br/>whisper.cpp"]
    INT["Detector de intents"]
    EXP["Motor de explicación"]
    TTS["TTS local"]
    PRE["Preprocesado<br/>segmentos, glosario,<br/>resumen, grafo"]
    DB[("SQLite<br/>+ índice vectorial")]
  end
  LLM(["LLM por API"])
  GH(["GitHub API"])
  Electron <-- "WebSocket localhost<br/>PCM + eventos" --> ORQ
  ORQ --> STT & INT & EXP & TTS
  INT & EXP & PRE --> LLM
  GH --> PRE --> DB
  ORQ --> DB
```

| Componente | Responsabilidad | Corre en |
| --- | --- | --- |
| Audio y UI | Captura con `getUserMedia` y cancelación de eco, VAD, reproducción, posición por palabra, pantallas | Electron (renderer) |
| Orquestador | Máquina de estados, cursor, pila de profundidad, prefetch, cancelación | Backend en Go |
| STT | Transcripción al terminar el turno | whisper.cpp desde Go |
| Detector de intents | Clasificar la transcripción | LLM chico por API |
| Motor de explicación | JSON de explicación y conversión a texto hablado | LLM por API |
| TTS | Voz en streaming con marcas por palabra | Motor local desde Go |
| Preprocesado | Segmentar, extraer, glosario, resumen, grafo, embeddings | Goroutine en el backend |
| Almacén | Documentos, caché, sesiones, eventos | SQLite + índice vectorial |

### 7.3 Detalles del backend

- Electron lanza el binario de Go al iniciar; se comunican por WebSocket en localhost con un token generado en cada arranque.
- El micrófono se procesa en Chromium. Al backend solo llega audio PCM de 16 kHz mientras hay voz. El TTS vuelve en chunks con sus marcas de palabra.
- Cada generación en curso (LLM o TTS) corre con su propio `context.Context`; el barge-in lo cancela.
- Arquitectura hexagonal: el orquestador en el núcleo y puertos para STT, TTS, LLM, fuente de specs y almacenamiento, con un adaptador por implementación (whisper.cpp, proveedor de LLM, GitHub, archivo local, SQLite). Fakes para tests.

## 8. Modelo de interrupción

Cualquier voz del usuario corta el audio y lleva la sesión a *Escuchando*; recién ahí se decide si era pregunta, comando o ruido.

```mermaid
stateDiagram-v2
  state Recorrido {
    Leyendo --> Explicando: fin
    Explicando --> Ventana: fin
    Ventana --> Leyendo: 1,5 s sin voz / siguiente párrafo
  }
  Recorrido --> Escuchando: voz detectada
  Escuchando --> Recorrido: ruido / retoma
  Escuchando --> Respondiendo: pregunta
  Respondiendo --> Escuchando: voz
  Respondiendo --> Recorrido: seguir / retoma
  Escuchando --> Pausado: pausa
  Pausado --> Escuchando: voz
```

*Navegar* sale de *Escuchando* y entra a *Leyendo* en otro párrafo.

### 8.1 Secuencia de un barge-in

1. **0 ms.** El VAD detecta voz con más de 120 ms de duración (filtra clics y golpes).
2. **< 50 ms.** Electron baja el TTS a cero y le pasa al orquestador la posición: segmento, frase y palabra.
3. **En paralelo.** El orquestador cancela generación y TTS en curso y guarda el ancla.
4. **Fin de turno.** whisper.cpp transcribe y el detector de intents clasifica.
5. **Decisión.** `ruido` retoma desde el inicio de la frase cortada; una pregunta pasa a *Respondiendo*.

### 8.2 Anclaje

El ancla es la frase que sonaba al cortar. Si se cortó en las primeras 3 palabras, el ancla es la frase anterior. Si la pregunta nombra un concepto, se busca en el párrafo actual y los 3 anteriores.

### 8.3 Pila de profundidad

Cada "¿por qué?" sobre la misma ancla apila un nivel, hasta el 3. Una pregunta sobre otra cosa reemplaza la pila. "Seguí" vacía la pila y retoma desde el inicio de la frase cortada.

## 9. Generación de explicaciones

### 9.1 Preprocesado (una vez por spec)

1. Segmentar en árbol sección → párrafo, con ids estables.
2. Extraer por párrafo: afirmaciones, decisiones, requisitos y términos definidos.
3. Glosario global y resumen del documento (~300 palabras).
4. Grafo de referencias: qué párrafos justifican, contradicen o dependen de cuáles.
5. Embeddings de párrafos para preguntas libres.

### 9.2 Contexto por explicación

Párrafo actual, ruta de secciones, resumen, vecinos en el grafo, entradas del glosario, título y descripción del PR, lo ya explicado en la sesión y el perfil del usuario.

### 9.3 Salida estructurada

```json
{
  "afirmacion": "Los eventos se entregan al-menos-una-vez",
  "razones": [
    {"texto": "Perder un pago es peor que duplicarlo", "origen": "spec", "ref": "§3.2"},
    {"texto": "Exactamente-una-vez exige coordinación costosa", "origen": "inferencia"}
  ],
  "supuestos": ["Los consumidores pueden ser idempotentes"],
  "alternativas": [],
  "confianza": "media"
}
```

Un segundo paso lo convierte en texto para el oído: frases de menos de 20 palabras, sin listas ni paréntesis, con el origen dicho en voz.

### 9.4 Niveles de profundidad

| Nivel | Qué responde |
| --- | --- |
| 0 | Qué dice el párrafo y su razón principal |
| 1 | Cadena de razonamiento y supuestos |
| 2 | Alternativas y costos de cada una |
| 3 | Primeros principios del dominio |

### 9.5 Reglas de fidelidad

- Una razón con origen `spec` o `pr` debe citar algo que exista; si no se verifica, se degrada a `inferencia`.
- Si el spec no justifica algo, decirlo antes de inferir.
- Nunca atribuir al autor una intención que no escribió.
- Con confianza baja, decirlo y ofrecer dejarlo como nota.

## 10. Modelo de datos

| Entidad | Campos clave | Notas |
| --- | --- | --- |
| Proyecto | id, host, owner, repo, rutas de specs, orden | Base de la lista de PRs |
| Documento | id, título, tipo de fuente (archivo, PR), hash de contenido, resumen, glosario | El hash invalida el caché |
| FuentePR | documento_id, proyecto_id, número, ruta, SHA base, SHA head, título, descripción | Specs de GitHub |
| ComentarioPR | fuentepr_id, autor, cuerpo, línea, segmento_id, hilo, fecha | Fase 2 |
| Segmento | id, documento_id, ruta de sección, orden, tipo, texto, estado de cambio, afirmaciones, embedding | Unidad de lectura |
| Referencia | origen_id, destino_id, tipo (justifica, depende, contradice) | Grafo |
| Explicación | segmento_id, nivel, modo, perfil, json, texto hablado, marcas por palabra | Caché |
| Sesión | id, documento_id, cursor, pila de profundidad, modo, SHA visto, estado | Retomar y detectar cambios |
| Evento | sesión_id, timestamp, tipo, transcripción, ancla, latencias | Resumen y métricas |

## 11. Requisitos no funcionales

| ID | Métrica | p50 | p95 |
| --- | --- | --- | --- |
| RNF-01 | Voz del usuario → audio del sistema cortado | 150 ms | 250 ms |
| RNF-02 | Fin de la pregunta → primer audio de la respuesta | 1,2 s | 2,5 s |
| RNF-03 | Fin de un párrafo → inicio del siguiente (con prefetch) | 0,3 s | 0,8 s |
| RNF-04 | Spec de 30 páginas → listo para empezar | 20 s | 60 s |
| RNF-05 | Interrupciones falsas por ruido o eco | < 1 cada 30 min | |

- **RNF-06 Privacidad:** spec, índice y sesiones en disco local, con opción de borrarlos. A la nube solo viaja el texto que necesita el LLM, con un proveedor que no entrene con los datos. El audio no se guarda.
- **RNF-07 Seguridad:** acceso de solo lectura a GitHub; token en el llavero del sistema operativo; WebSocket local con token por arranque.
- **RNF-08 Plataforma:** el MVP apunta a un sistema operativo; los demás en fase 2.

## 12. Riesgos

| Riesgo | Impacto | Mitigación |
| --- | --- | --- |
| El LLM inventa razones y las presenta como del spec | Alto | Salida estructurada con origen, verificación de citas, decir "el spec no lo justifica" |
| Barge-in falso por ruido, eco o un "ajá" | Medio | AEC, duración mínima de voz, intent `ruido` que retoma sin comentar |
| Pregunta anclada a la frase equivocada | Medio | Reglas de anclaje y búsqueda del concepto en párrafos recientes |
| Las explicaciones son tan largas como el spec | Alto | Límite de 45 s por párrafo, modo vistazo, medir abandono |
| Latencia alta en preguntas | Medio | Prefetch del nivel 1, streaming, frase puente si tarda más de 1 s |
| Costo por sesión del LLM | Bajo a medio | Caché por documento y nivel; modelo chico para intents |

## 13. Preguntas abiertas

- [ ] ¿Modo por defecto: leer o solo explicar? Se propone *solo explicar*; validar con 3 specs reales.
- [ ] ¿Qué motor local de TTS? Debe entregar marcas de tiempo por palabra.
- [ ] ¿Qué tamaño de modelo de Whisper y qué proveedor de LLM?
- [ ] ¿Con qué sistema operativo arranca el MVP?
- [ ] ¿Hace falta palabra de activación, o alcanza con hablar encima?
- [ ] Idiomas: MVP en español; specs en inglés explicados en español parece el caso más común.

## 14. Plan por fases

1. **MVP (uso personal).** Electron + backend en Go, whisper.cpp, LLM por API. Proyectos, lista de PRs abiertos, specs de un PR y modo solo cambios. Barge-in, intents `por_que`, `seguir`, `repetir`, `navegar`, `simplificar`, niveles 0 a 2, origen de cada razón. Sin persistencia de sesión. **Criterio de salida:** recorrer 3 specs reales de más de 15 páginas y preferirlo a leerlos.
2. **Fase 2.** Comentarios de review como evidencia, atajos de teclado, prefetch, notas, resumen exportable, retomar sesiones, perfil técnico, otros sistemas operativos.
3. **Fase 3.** ADRs, tickets y código del repo como evidencia; detección de huecos y contradicciones.
