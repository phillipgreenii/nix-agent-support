# pg-desk focus - plan rows and focus_selected annotations disagree

## What it means

A plan row has no matching `focus_selected` annotation (`row_without_annotation`), or an annotation names a period with no row (`annotation_without_row`), for over 15 minutes (`pg-desk-focus-annotation-divergence`, warning). A select was interrupted between its row write and its annotation write.

## Where to check

- `pg-desk focus show` for the period.
- `pg-desk doctor` prints the divergence counts by kind.

## Possible causes

- `pg-desk focus select` was killed or failed part-way.
- The store rejected one of the two writes.

## Resolution

Re-run `pg-desk focus select` for the period to repair it. The alert resolves once rows and annotations agree.
