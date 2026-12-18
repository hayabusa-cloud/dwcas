# dwcas

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/dwcas.svg)](https://pkg.go.dev/code.hybscloud.com/dwcas)
[![Benchmarks](https://github.com/hayabusa-cloud/dwcas/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/dwcas/actions/workflows/benchmarks.yml)
[![Codecov](https://codecov.io/gh/hayabusa-cloud/dwcas/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/dwcas)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Chargements, écritures et opérations de comparaison et d’échange (CAS) atomiques sur 128 bits en Go.

[English](README.md) | [简体中文](README.zh-CN.md) | [Español](README.es.md) | [日本語](README.ja.md) | **Français**

## Présentation

Un tampon circulaire réutilise ses emplacements. Entre le moment où une goroutine lit le curseur et celui où elle tente de le faire avancer, le curseur peut avoir fait un tour complet et retrouvé le même indice.

Avec `dwcas`, vous pouvez comparer l’indice et sa génération en une seule opération atomique. Un `Uint128` contient ces deux valeurs dans ses champs `Lo` et `Hi`, de type `uint64`. Si la génération a changé, la comparaison échoue même lorsque l’indice est identique. Les structures de données sans verrou peuvent ainsi détecter la réutilisation d’un emplacement et limiter le risque lié au problème ABA.

## Installation

Utilisez Go 1.27 ou une version ultérieure sur [amd64 ou arm64](#architectures-et-implémentations). Sur arm64 sans FEAT_LSE2, compilez avec `-tags=dwcas_llsc`.

```bash
go get code.hybscloud.com/dwcas
```

## Exemples

### Réserver un ticket

Dans cet anneau à quatre emplacements, `Lo` indique le prochain indice et `Hi` compte les tours complets. L’exemple suit les étapes de deux réservations qui partent de `{0 7}`. Le premier appelant réserve quatre tickets avec `TryAcqRel`, car seul le succès de la réservation l’intéresse.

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

La réservation du lot ramène l’indice à zéro et fait passer la génération à 8. Pour le second appelant, `AcqRel` renvoie `{0 8} false`. Comme un ticket de la nouvelle génération lui convient, il recalcule la paire suivante à partir de `prev` et réessaie une fois sans chargement supplémentaire. Cet appel réussit, renvoie le ticket `{0 8}` et fait avancer le curseur à `{1 8}`.

Un ticket désigne un emplacement. L’anneau doit encore permettre de savoir quand l’utilisateur précédent a fini de s’en servir. [Décider de réessayer](agents/retry.md) · [Mesurer les nouvelles tentatives](BENCHMARKS.md#cas-retries-under-contention)

### Publier une plage d’octets

Le producteur publie ensemble la position de départ (`Lo`) et la longueur (`Hi`) d’une plage non vide, toutes deux en octets. Avant `StoreRelease`, le lecteur voit encore une longueur nulle alors que le producteur a déjà copié `"hello"`.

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

Dès que `LoadAcquire` renvoie la paire publiée, le lecteur peut lire les octets initialisés. Le producteur conserve cette plage intacte jusqu’à la fin de la lecture. Si les goroutines se synchronisent uniquement au moyen de cette paire, `-race` peut signaler un conflit d’accès au tampon, car les opérations sur la paire utilisent du code assembleur sans instrumentation.

Vérifiez la disposition des champs avant de remplacer une paire entière. Dans un [anneau de tampons fournis à `io_uring` sous Linux](https://github.com/torvalds/linux/blob/v6.18/include/uapi/linux/io_uring.h#L816-L836), une écriture de 128 bits dans le premier descripteur écraserait aussi l’indice de fin de l’anneau, un champ de 16 bits situé à 14 octets du début du descripteur. Utilisez `uring.BufferRing.Add` pour écrire l’adresse, la longueur et l’identifiant du tampon, puis `Advance` pour le publier.

## Ordre des accès mémoire

`LoadRelaxed` et `LoadAcquire` renvoient une paire cohérente. `StoreRelaxed` et `StoreRelease` remplacent les deux mots sans condition.

Toutes les méthodes CAS comparent les deux mots à `old` et n’écrivent `new` que si les deux correspondent. Les méthodes `Try` ne renvoient `false` qu’en cas de différence. Les autres renvoient dans les deux cas la paire observée, suivie d’un booléen qui indique si l’échange a eu lieu.

| `bool` | `(Uint128, bool)` | Succès | Échec de la comparaison |
|---|---|---|---|
| `TryRelaxed` | `Relaxed` | relaxed | relaxed |
| `TryAcquire` | `Acquire` | acquire | relaxed |
| `TryRelease` | `Release` | release | relaxed |
| `TryAcqRel` | `AcqRel` | acquire-release | relaxed |

En cas de différence, seul l’ordre relaxed est garanti. Vous pouvez réutiliser la paire observée pour la comparaison suivante. Pour lire les données qu’elle décrit, utilisez une opération acquire qui observe leur publication.

Certaines implémentations offrent des garanties plus fortes. Sur amd64, un CAS avec `LOCK` garantit au moins l’ordre acquire-release dans les deux cas. Sur arm64, les méthodes CAS avec sémantique acquire l’appliquent aussi en cas de différence.

### Barrières manuelles

Sur arm64, ces barrières ordonnent les accès ordinaires à la mémoire partagée de type write-back dans le domaine de partage interne (Inner Shareable).

- `dwcas.BarrierAcquire` place les lectures antérieures avant les lectures et écritures ultérieures (`DMB ISHLD`).
- `dwcas.BarrierRelease` place les écritures antérieures avant les suivantes (`DMB ISHST`). Pour ordonner aussi les lectures antérieures, publiez avec une écriture release ou un CAS release qui réussit.
- `dwcas.BarrierFull` place toutes les lectures et écritures antérieures avant les lectures et écritures ultérieures (`DMB ISH`).

Sur amd64, les trois fonctions agissent comme des barrières de compilation. Le processeur peut réordonner une lecture par rapport à une écriture antérieure à une autre adresse.

## Alignement et placement

Utilisez `dwcas.New(lo, hi)` pour créer une paire indépendante. Le récepteur doit pointer vers une zone accessible en écriture et alignée sur 16 octets. Même un chargement ou un CAS qui échoue peut réécrire la valeur observée. La copie d’un `Uint128` ne conserve pas la garantie d’alignement. Pour les accès concurrents, utilisez les méthodes atomiques.

Pour placer une paire dans une tranche d’octets, `CanPlaceAlignedUint128` vérifie que `off` est positif ou nul et qu’il reste au moins 31 octets dans la tranche à partir de cette position. Si cette vérification échoue, `PlaceAlignedUint128` déclenche un panic. Sinon, la fonction renvoie le nombre d’octets utilisés (de 16 à 31, remplissage compris) et le pointeur aligné.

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

Conservez des références Go à la mémoire sous-jacente et au `*Uint128`. Ne convertissez pas le pointeur en `uintptr` pour le reconvertir ensuite en pointeur. Le ramasse-miettes ne peut pas suivre les adresses stockées dans `Lo` ou `Hi`. Une file peut conserver les pointeurs dans une tranche accessible et stocker les indices dans la paire.

Par défaut, l’appelant garantit l’alignement. Avec `-tags=dwcasdebug`, les méthodes atomiques déclenchent un panic si le récepteur est nil ou mal aligné.

## Architectures et implémentations

`dwcas` utilise `unsafe` et du code assembleur. Sur les architectures autres qu’amd64 et arm64, les méthodes atomiques et les barrières manuelles déclenchent un panic.

- **amd64** exige `CMPXCHG16B`. Le CAS et les accès par défaut à la paire utilisent `LOCK CMPXCHG16B`. Les écritures sont retentées si les valeurs diffèrent.
- **amd64 avec `-tags=dwcas_avx`** utilise une instruction `VMOVDQA` alignée par chargement ou écriture indépendante. Le système d’exploitation doit activer AVX et le processeur doit garantir l’atomicité des accès vectoriels alignés de 16 octets en mémoire write-back. Le CAS reste inchangé.
- **arm64** utilise la famille `CASP` de LSE pour le CAS. Les chargements et écritures par défaut exigent FEAT_LSE2 et une mémoire Normal avec les attributs Inner et Outer Write-Back, comme celle du tas Go. Un chargement acquire ajoute `DMB ISHLD` après `LDP`. Une écriture release ajoute `DMB ISH` avant `STP`.
- **arm64 avec `-tags=dwcas_llsc`** associe `LDXP` ou `LDAXP` à `STXP` ou `STLXP`. Il suffit qu’un mot diffère pour que `Try` détecte un échec. Les chargements et les CAS qui renvoient la paire en cas de différence valident les deux mots en les réécrivant. La perte de la réservation exclusive peut entraîner un nombre illimité de tentatives.

## Licence

[MIT](LICENSE)

©2025 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
