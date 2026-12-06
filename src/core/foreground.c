#include "foreground.h"

#include <errno.h>

FastDBStatus fdb_foreground_init(FDBForeground *queue)
{
    *queue = (FDBForeground){0};
    int error = pthread_mutex_init(&queue->mutex, NULL);
    if (error == 0) {
        error = pthread_cond_init(&queue->ready, NULL);
        if (error == 0)
            return FASTDB_OK;
        pthread_mutex_destroy(&queue->mutex);
    }
    return error == ENOMEM ? FASTDB_OUT_OF_MEMORY : FASTDB_IO_ERROR;
}

void fdb_foreground_destroy(FDBForeground *queue)
{
    pthread_cond_destroy(&queue->ready);
    pthread_mutex_destroy(&queue->mutex);
}

void fdb_foreground_lock(FDBForeground *queue, pthread_mutex_t *data)
{
    pthread_mutex_lock(&queue->mutex);
    uint64_t ticket = queue->next++;
    while (ticket != queue->serving)
        pthread_cond_wait(&queue->ready, &queue->mutex);
    pthread_mutex_unlock(&queue->mutex);

    /* Only the head waits on the data mutex. Do not hold the queue mutex
       while waiting, since the data owner may need to advance the queue. */
    pthread_mutex_lock(data);
    pthread_mutex_lock(&queue->mutex);
    ++queue->serving;
    if (queue->serving != queue->next)
        pthread_cond_broadcast(&queue->ready);
    pthread_mutex_unlock(&queue->mutex);
}
