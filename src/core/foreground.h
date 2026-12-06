#ifndef FASTDB_FOREGROUND_H
#define FASTDB_FOREGROUND_H

#include "fastdb/fastdb.h"
#include <pthread.h>

typedef struct FDBForeground {
    pthread_mutex_t mutex;
    pthread_cond_t ready;
    uint64_t next;
    uint64_t serving;
} FDBForeground;

FastDBStatus fdb_foreground_init(FDBForeground *queue);
void fdb_foreground_destroy(FDBForeground *queue);
/* Returns holding data. The caller releases data as usual. */
void fdb_foreground_lock(FDBForeground *queue, pthread_mutex_t *data);

#endif
