# dwcas

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/dwcas.svg)](https://pkg.go.dev/code.hybscloud.com/dwcas)
[![Benchmarks](https://github.com/hayabusa-cloud/dwcas/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/dwcas/actions/workflows/benchmarks.yml)
[![Codecov](https://codecov.io/gh/hayabusa-cloud/dwcas/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/dwcas)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Operaciones atómicas de carga, escritura y comparación e intercambio (CAS) de 128 bits para Go.

[English](README.md) | [简体中文](README.zh-CN.md) | **Español** | [日本語](README.ja.md) | [Français](README.fr.md)

## Descripción general

Un búfer circular reutiliza sus posiciones. Desde que una goroutine lee el cursor hasta que intenta avanzarlo, este puede haber dado una vuelta completa y volver a tener el mismo índice.

Con `dwcas` puedes comparar el índice y su generación en una sola operación atómica. Un `Uint128` guarda ambos valores en dos campos de tipo `uint64`, `Lo` y `Hi`. Si la generación es distinta, la comparación falla aunque coincida el índice. Así se puede detectar la reutilización de una posición en estructuras de datos sin bloqueos y mitigar el problema ABA.

## Instalación

Usa Go 1.27 o posterior en [amd64 o arm64](#arquitecturas-y-backends-compatibles). En arm64 sin FEAT_LSE2, compila con `-tags=dwcas_llsc`.

```bash
go get code.hybscloud.com/dwcas
```

## Ejemplos

### Reservar un turno

En este búfer circular de cuatro posiciones, `Lo` indica el siguiente índice y `Hi` cuenta las vueltas completas. El ejemplo muestra paso a paso cómo dos operaciones parten de `{0 7}`. La primera reserva cuatro turnos con `TryAcqRel`, ya que solo necesita saber si la reserva tuvo éxito.

```go
const slots = 4
advance := func(p dwcas.Uint128, n uint64) dwcas.Uint128 {
	i := p.Lo + n
	return dwcas.Uint128{Lo: i % slots, Hi: p.Hi + i/slots}
}

cursor := dwcas.New(0, 7)
want := cursor.LoadRelaxed()
fmt.Println(cursor.TryAcqRel(want, advance(want, slots))) // true

prev, ok := cursor.AcqRel(want, advance(want, 1))
fmt.Println(prev, ok) // {0 8} false
if !ok {
	fmt.Println(cursor.AcqRel(prev, advance(prev, 1))) // {0 8} true
}
fmt.Println(cursor.LoadRelaxed()) // {1 8}
```

La reserva por lotes deja el índice en cero y avanza la generación a 8. La segunda operación llama a `AcqRel` y obtiene `{0 8} false`. Como admite un turno de la nueva generación, vuelve a calcular el siguiente par a partir de `prev` y lo intenta una vez más sin otra carga. La llamada devuelve el turno reservado `{0 8}` y el cursor avanza a `{1 8}`.

El turno identifica una posición. El búfer aún necesita un mecanismo para saber cuándo ha terminado de usarla el ocupante anterior. [Decidir si se debe reintentar](agents/retry.md) · [Medir los reintentos](BENCHMARKS.md#cas-retries-under-contention)

### Publicar un rango de bytes

El productor publica juntos el desplazamiento (`Lo`) y la longitud (`Hi`) en bytes de un bloque de datos no vacío. Antes de `StoreRelease`, el lector sigue viendo una longitud de cero aunque el productor ya haya copiado `"hello"`.

```go
buffer := make([]byte, 64)
published := dwcas.New(0, 0)

const offset = 8
n := copy(buffer[offset:], "hello")
fmt.Println(published.LoadAcquire().Hi) // 0

published.StoreRelease(dwcas.Uint128{Lo: offset, Hi: uint64(n)})
span := published.LoadAcquire()
if span.Hi != 0 {
	fmt.Printf("%s\n", buffer[span.Lo:span.Lo+span.Hi]) // hello
}
```

Cuando `LoadAcquire` observa el par publicado, el lector puede leer los bytes inicializados. El productor mantiene ese rango intacto hasta que el lector termina. Si las goroutines se sincronizan solo mediante el par, `-race` puede señalar una carrera de datos en el búfer porque las operaciones usan ensamblador sin instrumentar.

Comprueba la disposición de los campos antes de reemplazar el par completo. En un [anillo de búferes de `io_uring` en Linux](https://github.com/torvalds/linux/blob/v6.18/include/uapi/linux/io_uring.h#L816-L836), una escritura de 128 bits en el primer descriptor también sobrescribiría el índice de cola de 16 bits situado a 14 bytes del inicio. Usa `uring.BufferRing.Add` para escribir la dirección, la longitud y el identificador del búfer, y luego `Advance` para publicarlo.

## Orden de memoria

`LoadRelaxed` y `LoadAcquire` devuelven un par coherente. `StoreRelaxed` y `StoreRelease` reemplazan ambas palabras de forma incondicional.

Todos los métodos CAS comparan ambas palabras con `old` y solo escriben `new` si las dos coinciden. Los métodos `Try` solo devuelven `false` si hay una discrepancia. Los demás devuelven el par observado en ambos casos, seguido de un booleano que indica si se realizó el intercambio.

| `bool` | `(Uint128, bool)` | Éxito | Discrepancia |
|---|---|---|---|
| `TryRelaxed` | `Relaxed` | relaxed | relaxed |
| `TryAcquire` | `Acquire` | acquire | relaxed |
| `TryRelease` | `Release` | release | relaxed |
| `TryAcqRel` | `AcqRel` | acquire-release | relaxed |

Si los valores no coinciden, solo se garantiza el orden relajado. Puedes reutilizar el par observado en la siguiente comparación. Para leer los datos que describe, usa una operación acquire que observe su publicación.

Algunos backends ofrecen garantías más fuertes. En amd64, un CAS con `LOCK` proporciona al menos el orden acquire-release en ambos casos. En arm64, los métodos CAS con semántica acquire también la aplican cuando los valores no coinciden.

### Barreras manuales

En arm64, estas barreras ordenan los accesos ordinarios a la memoria compartida de tipo write-back dentro del dominio inner-shareable.

- `dwcas.BarrierAcquire` ordena las lecturas anteriores antes de las lecturas y escrituras posteriores (`DMB ISHLD`).
- `dwcas.BarrierRelease` ordena las escrituras anteriores antes de las posteriores (`DMB ISHST`). Para ordenar también las lecturas anteriores, publica con una escritura release o con un CAS release que tenga éxito.
- `dwcas.BarrierFull` ordena todas las lecturas y escrituras anteriores antes de las posteriores (`DMB ISH`).

En amd64, las tres funciones actúan como barreras del compilador. El procesador puede adelantar una lectura a una escritura anterior en otra dirección.

## Alineación y colocación

Usa `dwcas.New(lo, hi)` para crear un par independiente. El receptor debe apuntar a memoria escribible alineada a 16 bytes. Incluso una carga o un CAS fallido pueden volver a escribir el valor observado. Al copiar un `Uint128` se pierde la garantía de alineación. Usa los métodos atómicos para los accesos concurrentes.

Para colocar el par en un slice de bytes, `CanPlaceAlignedUint128` comprueba que `off` no sea negativo y que queden al menos 31 bytes en el slice a partir de `off`. Si la comprobación falla, `PlaceAlignedUint128` provoca un panic. Si tiene éxito, devuelve el número de bytes utilizados (entre 16 y 31, incluido el relleno) y el puntero alineado.

```go
off := 7
buf := make([]byte, off+31)
fmt.Println(dwcas.CanPlaceAlignedUint128(buf[:off+30], off)) // false

n, pair := dwcas.PlaceAlignedUint128(buf, off)
pair.StoreRelaxed(dwcas.Uint128{Lo: 1, Hi: 2})
off += n
fmt.Println(pair.LoadRelaxed())                     // {1 2}
fmt.Println(dwcas.CanPlaceAlignedUint128(buf, off)) // false
```

Conserva referencias de Go a la memoria subyacente y al `*Uint128`. No conviertas el puntero a `uintptr` para luego volver a convertirlo en puntero. El recolector de basura no puede rastrear las direcciones almacenadas en `Lo` o `Hi`. Una cola puede mantener los punteros en un slice accesible y guardar los índices en el par.

En las compilaciones normales, quien llama garantiza la alineación. Con `-tags=dwcasdebug`, los métodos atómicos provocan un panic si el receptor es nil o está mal alineado.

## Arquitecturas y backends compatibles

`dwcas` usa `unsafe` y ensamblador. En arquitecturas distintas de amd64 y arm64, los métodos atómicos y las barreras manuales provocan un panic.

- **amd64** requiere `CMPXCHG16B`. El CAS y los accesos predeterminados al par usan `LOCK CMPXCHG16B`. Las escrituras se reintentan si los valores no coinciden.
- **amd64 con `-tags=dwcas_avx`** usa una instrucción `VMOVDQA` alineada por cada carga o escritura independiente. El sistema operativo debe habilitar AVX y la CPU debe garantizar la atomicidad de los accesos vectoriales alineados de 16 bytes a memoria write-back. El CAS no cambia.
- **arm64** usa la familia `CASP` de LSE para el CAS. Las cargas y escrituras predeterminadas del par requieren FEAT_LSE2 y memoria Normal con atributos Inner y Outer Write-Back, como la del heap de Go. Una carga acquire añade `DMB ISHLD` después de `LDP`. Una escritura release añade `DMB ISH` antes de `STP`.
- **arm64 con `-tags=dwcas_llsc`** usa `LDXP` o `LDAXP` con `STXP` o `STLXP`. Basta con que difiera una palabra para que `Try` detecte una discrepancia. Las cargas y los métodos CAS que devuelven el par en caso de discrepancia validan ambas palabras volviendo a escribirlas. La pérdida de la reserva exclusiva puede dar lugar a un número ilimitado de reintentos.

## Licencia

[MIT](LICENSE)

©2025 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
